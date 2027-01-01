// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
)

// acp_agents lets Agents manage custom command ACP agents of their Space.
// Profiles are saved through the same path as PUT /acp/agents/{id}. What an
// Agent created, who changed what and the last test result live beside the
// ACP section under acpAgentMeta, so a person can always see agent changes.

const (
	codeACPAgentContainerRequired = "acp_agent_container_required"
	codeACPAgentCatalogReadonly   = "acp_agent_catalog_readonly"
	codeACPAgentSecretRefused     = "acp_agent_secret_refused"
	codeACPAgentForbidden         = "acp_agent_forbidden"
	codeACPAgentCommandMissing    = "acp_agent_command_missing"
	codeACPAgentNotACP            = "acp_agent_not_acp"
	codeACPAgentInvalid           = "acp_agent_invalid"
	codeACPAgentNotFound          = "acp_agent_not_found"
	codeACPAgentBusy              = "acp_agent_busy"
	codeACPAgentTestFailed        = "acp_agent_test_failed"
	codeACPAgentTestCustomOnly    = "acp_agent_test_custom_only"
)

const acpAgentMetaKey = "acpAgentMeta"

// acpAgentTestTimeout bounds one test end to end, runner round trip included.
var acpAgentTestTimeout = 25 * time.Second

type acpAgentsCaller struct {
	tenant, space, agent, session string
	actor                         httpx.Principal
	hasActor, signedIn, botMode   bool
	via                           string // "zakura" (Agent run) or "acp" (ACP conversation over MCP)
}

type acpAgentActorRecord struct {
	Kind      string `json:"kind"`
	AgentID   string `json:"agentId"`
	SessionID string `json:"sessionId"`
	UserID    string `json:"userId"`
	At        string `json:"at"`
}

type acpAgentTestRecord struct {
	OK              bool           `json:"ok"`
	At              string         `json:"at"`
	Code            string         `json:"code,omitempty"`
	Message         string         `json:"message,omitempty"`
	AgentName       string         `json:"agentName,omitempty"`
	AgentVersion    string         `json:"agentVersion,omitempty"`
	ProtocolVersion any            `json:"protocolVersion,omitempty"`
	Capabilities    map[string]any `json:"capabilities,omitempty"`
	AuthMethods     []any          `json:"authMethods,omitempty"`
}

type acpAgentMeta struct {
	CreatedBy   *acpAgentActorRecord `json:"createdBy,omitempty"`
	UpdatedBy   *acpAgentActorRecord `json:"updatedBy,omitempty"`
	Description string               `json:"description,omitempty"`
	LastTest    *acpAgentTestRecord  `json:"lastTest,omitempty"`
}

// acpAgentWritableByAgent is the one rule for which ACP configs an Agent may
// change or delete. Every custom command agent qualifies, whoever created it;
// catalog agents (Codex, Claude Code, …) stay with people.
func acpAgentWritableByAgent(setup acpSetup) error {
	if acpSetupIsCatalog(setup.ID) {
		return toolCoded(codeACPAgentCatalogReadonly, "目录中的代理（如 Codex、Claude Code）只能由人在 ACP 代理设置中修改。")
	}
	return nil
}

func acpSetupIsCatalog(id string) bool {
	_, ok := acpBuiltinProfile(id)
	return ok
}

func readACPAgentMeta(cfg map[string]any) map[string]acpAgentMeta {
	out := map[string]acpAgentMeta{}
	if raw, ok := cfg[acpAgentMetaKey]; ok {
		if encoded, err := json.Marshal(raw); err == nil {
			_ = json.Unmarshal(encoded, &out)
		}
	}
	if out == nil {
		out = map[string]acpAgentMeta{}
	}
	return out
}

func (h *handler) updateACPAgentMeta(ctx context.Context, tenant, space string, fn func(map[string]acpAgentMeta)) error {
	_, err := h.store.mutateSpaceConfig(ctx, tenant, space, func(cfg map[string]any) error {
		meta := readACPAgentMeta(cfg)
		fn(meta)
		if len(meta) == 0 {
			delete(cfg, acpAgentMetaKey)
		} else {
			cfg[acpAgentMetaKey] = meta
		}
		return nil
	})
	return err
}

// forgetACPAgentMeta drops the agent marks of a deleted profile, so a later
// config with the same id starts clean. mutateSpaceACP exposes only the ACP
// section, so this is a second short write right after the delete.
func (h *handler) forgetACPAgentMeta(ctx context.Context, tenant, space, id string) {
	_ = h.updateACPAgentMeta(context.WithoutCancel(ctx), tenant, space, func(meta map[string]acpAgentMeta) {
		delete(meta, id)
	})
}

var (
	acpAgentCommandPattern = regexp.MustCompile(`^[A-Za-z0-9._+@/-]{1,256}$`)
	acpAgentEnvNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	acpSecretNamePattern   = regexp.MustCompile(`(?i)(_KEY|_TOKEN|_SECRET)$|PASSWORD|PASSWD|^(API_?KEY|TOKEN|SECRET|AUTH_TOKEN)$`)
	acpSecretValuePattern  = regexp.MustCompile(`(?i)^(sk-|sk_live_|sk_test_|rk_live_|ghp_|gho_|ghu_|ghs_|github_pat_|glpat-|xox[abprs]-|akia|asia|aiza|ya29\.|eyj[a-z0-9_-]{8,}\.)|bearer\s+\S+|-----begin [a-z ]*private key-----`)
	acpUUIDPattern         = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// acpSecretName refuses names that credentials use. It also covers every name
// the settings page masks, so nothing an Agent writes is hidden from people.
func acpSecretName(name string) bool {
	normalized := strings.ToUpper(strings.ReplaceAll(strings.Trim(name, "-"), "-", "_"))
	return acpSecretNamePattern.MatchString(normalized) || acpSensitiveKey.MatchString(name)
}

func acpLooksSecret(value string) bool {
	v := strings.TrimSpace(value)
	if acpSecretValuePattern.MatchString(v) {
		return true
	}
	if len(v) < 32 || strings.ContainsAny(v, " /\\:.") || acpUUIDPattern.MatchString(v) {
		return false
	}
	letters, digits := 0, 0
	for _, r := range v {
		switch {
		case unicode.IsLetter(r):
			letters++
		case unicode.IsDigit(r):
			digits++
		case r == '_' || r == '-' || r == '+' || r == '=':
		default:
			return false
		}
	}
	return letters >= 8 && digits >= 4
}

// acpSecretArgIndexes reports arguments that carry a credential: a secret
// looking value, `--token=…`, or the value after `--api-key`.
func acpSecretArgIndexes(args []string) []int {
	var out []int
	for i, arg := range args {
		if acpLooksSecret(arg) {
			out = append(out, i)
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, value, inline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if !acpSecretNamePattern.MatchString(strings.ToUpper(strings.ReplaceAll(name, "-", "_"))) {
			continue
		}
		if inline && value != "" {
			out = append(out, i)
		} else if !inline && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			out = append(out, i+1)
		}
	}
	return out
}

func acpRedactedArgs(args []string) []string {
	out := append([]string{}, args...)
	for _, i := range acpSecretArgIndexes(args) {
		if name, _, inline := strings.Cut(out[i], "="); inline && strings.HasPrefix(name, "-") {
			out[i] = name + "=***"
		} else {
			out[i] = "***"
		}
	}
	return out
}

func acpEnvNames(env map[string]string) []string {
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func validACPText(value string, limit int) bool {
	if len([]rune(value)) > limit {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

type acpAgentsInput struct {
	Action      string          `json:"action"`
	ID          string          `json:"id"`
	Name        *string         `json:"name"`
	Description *string         `json:"description"`
	Command     *string         `json:"command"`
	Args        *[]string       `json:"args"`
	Env         json.RawMessage `json:"env"`
	Enabled     *bool           `json:"enabled"`
}

func secretRefused() error {
	return toolCoded(codeACPAgentSecretRefused, "凭据只能由人在 ACP 代理设置中填写，不能通过工具写入。去掉看起来像密钥的环境变量或参数后再试。")
}

// validateACPAgentInput checks every field an Agent may write. It refuses
// anything that looks like a credential instead of storing it.
func validateACPAgentInput(in acpAgentsInput) (env map[string]string, err error) {
	invalid := func(message string) error { return toolCoded(codeACPAgentInvalid, message) }
	if in.Name != nil && (strings.TrimSpace(*in.Name) == "" || !validACPText(*in.Name, 80)) {
		return nil, invalid("name 需要 1–80 个字符，不能有控制字符。")
	}
	if in.Description != nil && !validACPText(*in.Description, 500) {
		return nil, invalid("description 最多 500 个字符。")
	}
	if in.Command != nil && !acpAgentCommandPattern.MatchString(strings.TrimSpace(*in.Command)) {
		return nil, invalid("command 是一个可执行文件名或路径，不能有空格；参数放在 args 里。")
	}
	if in.Args != nil {
		if len(*in.Args) > 32 {
			return nil, invalid("args 最多 32 项。")
		}
		for _, arg := range *in.Args {
			if strings.ContainsRune(arg, 0) || len(arg) > 2000 {
				return nil, invalid("每个参数最多 2000 字节。")
			}
		}
		if len(acpSecretArgIndexes(*in.Args)) != 0 {
			return nil, secretRefused()
		}
	}
	if len(in.Env) != 0 && string(in.Env) != "null" {
		var raw map[string]any
		if json.Unmarshal(in.Env, &raw) != nil {
			return nil, invalid("env 是名称到字符串值的对象。")
		}
		if len(raw) > 32 {
			return nil, invalid("env 最多 32 项。")
		}
		env = map[string]string{}
		for name, value := range raw {
			text, ok := value.(string)
			if !ok || !acpAgentEnvNamePattern.MatchString(name) || len(text) > 2000 || strings.ContainsRune(text, 0) {
				return nil, invalid("env 名称只能用字母、数字和下划线，值是最多 2000 字节的字符串。")
			}
			if acpSecretName(name) || acpLooksSecret(text) {
				return nil, secretRefused()
			}
			env[name] = text
		}
	}
	return env, nil
}

func acpAgentIDCandidate(in acpAgentsInput) string {
	base := strings.TrimSpace(in.ID)
	if base == "" && in.Name != nil {
		base = *in.Name
	}
	if base == "" && in.Command != nil {
		base = path.Base(strings.TrimSpace(*in.Command))
	}
	var b strings.Builder
	for _, r := range strings.ToLower(base) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		case b.Len() > 0:
			b.WriteRune('-')
		}
	}
	id := strings.Trim(b.String(), "-._")
	if len(id) > 40 {
		id = strings.Trim(id[:40], "-._")
	}
	if id == "" {
		id = "custom-agent"
	}
	return id
}

// runACPAgentsTool is the Zakura Agent run entry point.
func (h *handler) runACPAgentsTool(ctx context.Context, tenant, agent, session string, raw json.RawMessage) (json.RawMessage, error) {
	if session == "" {
		return nil, errors.New("acp_agents requires an active session")
	}
	a, err := h.store.GetAgent(ctx, tenant, agent)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.SpaceID) == "" {
		return nil, errors.New("agent must belong to a Space")
	}
	sess, err := h.store.GetSession(ctx, tenant, agent, session)
	if err != nil {
		return nil, err
	}
	actor, hasActor := httpx.PrincipalFrom(ctx)
	return h.runACPAgents(ctx, acpAgentsCaller{
		tenant: tenant, space: a.SpaceID, agent: agent, session: session,
		actor: actor, hasActor: hasActor, signedIn: hasActor && !actor.APIKey && !actor.OAuth && actor.UserID != "",
		botMode: sessionBotOrigin(sess).BotMode, via: "zakura",
	}, raw)
}

func (h *handler) runACPAgents(ctx context.Context, c acpAgentsCaller, raw json.RawMessage) (json.RawMessage, error) {
	var in acpAgentsInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	s, cfg, err := h.acpSpace(ctx, c.tenant, "", c.space)
	if err != nil {
		return nil, err
	}
	if in.Action == "list" {
		return h.listACPAgents(s, cfg)
	}
	switch in.Action {
	case "create", "update", "delete", "test":
	default:
		return nil, errors.New("action must be list, create, update, delete or test")
	}
	if err := h.authorizeACPAgentChange(ctx, c); err != nil {
		return nil, err
	}
	if in.Action != "delete" && s.WorkspaceKind == "host" {
		return nil, toolCoded(codeACPAgentContainerRequired, "这个空间的工作区直接运行在主机上。Agent 只能在容器工作区里添加或运行自定义 ACP 代理。")
	}
	if in.Action == "test" {
		return h.testACPAgent(ctx, c, s, cfg, strings.TrimSpace(in.ID))
	}
	env, err := validateACPAgentInput(in)
	if err != nil {
		return nil, err
	}
	return h.changeACPAgent(ctx, c, s, cfg, in, env)
}

func (h *handler) authorizeACPAgentChange(ctx context.Context, c acpAgentsCaller) error {
	deny := toolCoded(codeACPAgentForbidden, "只有能管理此空间 ACP 设置的登录用户发起的对话，才能新建、修改、删除或测试 ACP 代理。")
	a := c.actor
	if c.botMode || !c.hasActor || !c.signedIn || a.APIKey || a.OAuth || a.UserID == "" || a.TenantID != c.tenant || a.IsResourceBound() {
		return deny
	}
	if httpx.AuthorizeResource(ctx, h.deps, a, c.space, "") != nil {
		return deny
	}
	// The conversation's user must hold agents.manage now, as over HTTP.
	_, set, err := httpx.LoadPermissions(ctx, h.deps, c.tenant, a.UserID)
	if err != nil {
		return deny
	}
	if !set.Has(perm.AgentsManage) {
		return toolCoded(codeACPAgentForbidden, httpx.PermissionDeniedMessage("管理 Agent"))
	}
	return nil
}

func acpAgentListEntry(s Space, setup acpSetup, meta acpAgentMeta, defaultRuntime string) map[string]any {
	catalog := acpSetupIsCatalog(setup.ID)
	entry := map[string]any{
		"id": setup.ID, "name": acpProfileForSetup(setup).DisplayName, "enabled": setup.Enabled,
		"kind": "custom", "runsIn": "host", "createdBy": meta.CreatedBy, "lastTest": meta.LastTest,
		"default": setup.ID == defaultRuntime,
	}
	if acpSetupRunsInContainer(s, setup) {
		entry["runsIn"] = "container"
	}
	if catalog {
		entry["kind"], entry["adapter"] = "catalog", acpAdapterID(setup.ID)
	} else {
		entry["command"], entry["args"], entry["envNames"] = setup.Command, acpRedactedArgs(setup.Args), acpEnvNames(setup.Env)
	}
	if meta.Description != "" {
		entry["description"] = meta.Description
	}
	if meta.UpdatedBy != nil {
		entry["updatedBy"] = meta.UpdatedBy
	}
	return entry
}

// listACPAgents reads the stored configuration only: no probe, no runner call.
func (h *handler) listACPAgents(s Space, cfg map[string]any) (json.RawMessage, error) {
	parsed := parseACPConfig(acpMap(cfg))
	meta := readACPAgentMeta(cfg)
	ids := make([]string, 0, len(parsed.Agents))
	for id := range parsed.Agents {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	agents := make([]map[string]any, 0, len(ids))
	for _, id := range ids {
		agents = append(agents, acpAgentListEntry(s, parsed.Agents[id], meta[id], parsed.DefaultRuntime))
	}
	return builtinJSON(map[string]any{"agents": agents, "defaultRuntime": parsed.DefaultRuntime, "workspaceKind": s.WorkspaceKind})
}

func acpAgentAuditView(s Space, setup *acpSetup, meta acpAgentMeta) map[string]any {
	if setup == nil {
		return nil
	}
	view := acpAgentListEntry(s, *setup, meta, "")
	delete(view, "lastTest")
	delete(view, "default")
	return view
}

func (h *handler) changeACPAgent(ctx context.Context, c acpAgentsCaller, s Space, cfg map[string]any, in acpAgentsInput, env map[string]string) (json.RawMessage, error) {
	id := strings.ToLower(strings.TrimSpace(in.ID))
	if in.Action != "create" && id == "" {
		return nil, toolCoded(codeACPAgentInvalid, "需要 id。用 list 查看现有代理。")
	}
	if in.Action == "create" && (in.Command == nil || strings.TrimSpace(*in.Command) == "") {
		return nil, toolCoded(codeACPAgentInvalid, "create 需要 command。")
	}
	if in.Action == "create" && in.ID != "" && (!acpProfileIDPattern.MatchString(id) || acpInstanceID.MatchString(id)) {
		return nil, toolCoded(codeACPAgentInvalid, "id 只能用小写字母、数字、点、下划线和连字符，最多 48 个字符。")
	}
	var before, after *acpSetup
	_, err := h.mutateSpaceACP(ctx, c.tenant, s.ID, acpMap(cfg), func(previous map[string]any) (map[string]any, error) {
		parsed := parseACPConfig(previous)
		before, after = nil, nil
		switch in.Action {
		case "create":
			if in.ID == "" {
				// Pick a free id against the latest configuration on every CAS retry.
				base := acpAgentIDCandidate(in)
				id = base
				for n := 2; parsed.Agents[id].ID != "" || acpSetupIsCatalog(id) || !acpProfileIDPattern.MatchString(id); n++ {
					if n > 99 {
						return nil, toolCoded(codeACPAgentInvalid, "找不到可用的 id，请指定 id。")
					}
					id = fmt.Sprintf("%s-%d", base, n)
				}
			} else if _, exists := parsed.Agents[id]; exists || acpSetupIsCatalog(id) {
				return nil, toolCoded(codeACPAgentInvalid, "id "+id+" 已被使用。")
			}
			name := id
			if in.Name != nil {
				name = strings.TrimSpace(*in.Name)
			}
			enabled := in.Enabled == nil || *in.Enabled
			args := []string{}
			if in.Args != nil {
				args = *in.Args
			}
			envAny := map[string]any{}
			for k, v := range env {
				envAny[k] = v
			}
			next := parseACPSetup(id, map[string]any{
				"enabled": enabled, "setupMode": "self", "displayName": name, "command": strings.TrimSpace(*in.Command),
				"args": args, "env": envAny, "managed": map[string]any{}, "modelProvider": "native",
			}, false)
			after = &next
		case "update", "delete":
			existing, exists := parsed.Agents[id]
			if !exists {
				return nil, toolCoded(codeACPAgentNotFound, "没有 id 为 "+id+" 的 ACP 代理。")
			}
			if err := acpAgentWritableByAgent(existing); err != nil {
				return nil, err
			}
			copied := existing
			before = &copied
			if in.Action == "delete" {
				delete(parsed.Agents, id)
				if parsed.DefaultRuntime == id {
					parsed.DefaultRuntime = acpZakuraRuntimeID
				}
				return acpConfigJSON(parsed, previous), nil
			}
			next := existing
			next.Managed = cloneStringMap(existing.Managed)
			if in.Name != nil {
				next.DisplayName = strings.TrimSpace(*in.Name)
			}
			if in.Command != nil {
				next.Command = strings.TrimSpace(*in.Command)
			}
			if in.Args != nil {
				next.Args = append([]string{}, (*in.Args)...)
			}
			if in.Enabled != nil {
				next.Enabled = *in.Enabled
			}
			if env != nil || len(in.Env) != 0 {
				// The tool replaces the variables it can see. Credentials a
				// person entered stay as they are.
				merged := map[string]string{}
				for name, value := range existing.Env {
					if acpSecretName(name) {
						merged[name] = value
					}
				}
				for name, value := range env {
					merged[name] = value
				}
				next.Env = merged
			}
			after = &next
		}
		one := acpConfig{Agents: map[string]acpSetup{id: *after}}
		saved := mergeACPConfig(parsed, one).Agents[id]
		parsed.Agents[id] = saved
		if _, err := h.ensureSpaceACPZakuraRoutes(ctx, c.actor, s, &parsed); err != nil {
			return nil, err
		}
		saved = parsed.Agents[id]
		after = &saved
		return acpConfigJSON(parsed, previous), nil
	})
	if err != nil {
		if errors.Is(err, errACPRuntimeBusy) {
			return nil, toolCoded(codeACPAgentBusy, "这个代理正在运行。等当前对话结束后再修改。")
		}
		return nil, err
	}
	now := runtimeTimeString(h.store.now())
	record := &acpAgentActorRecord{Kind: "agent", AgentID: c.agent, SessionID: c.session, UserID: c.actor.UserID, At: now}
	var beforeMeta, afterMeta acpAgentMeta
	metaErr := h.updateACPAgentMeta(ctx, c.tenant, s.ID, func(meta map[string]acpAgentMeta) {
		beforeMeta = meta[id]
		switch in.Action {
		case "delete":
			delete(meta, id)
			return
		case "create":
			afterMeta = acpAgentMeta{CreatedBy: record}
		default:
			afterMeta = beforeMeta
			afterMeta.UpdatedBy = record
			if in.Command != nil || in.Args != nil || len(in.Env) != 0 {
				// A changed launch invalidates the last test.
				afterMeta.LastTest = nil
			}
		}
		if in.Description != nil {
			afterMeta.Description = strings.TrimSpace(*in.Description)
		}
		meta[id] = afterMeta
	})
	h.auditACPAgentChange(ctx, c, "acp_agent."+in.Action, id, map[string]any{
		"before": acpAgentAuditView(s, before, beforeMeta),
		"after":  acpAgentAuditView(s, after, afterMeta),
	})
	if in.Action == "delete" {
		return builtinJSON(map[string]any{"deleted": true, "id": id})
	}
	out := acpAgentListEntry(s, *after, afterMeta, "")
	delete(out, "default")
	if metaErr != nil {
		out["warning"] = "代理已保存，但记录创建者信息失败：" + metaErr.Error()
	}
	return builtinJSON(out)
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func (h *handler) auditACPAgentChange(ctx context.Context, c acpAgentsCaller, action, id string, detail map[string]any) {
	detail["spaceId"], detail["sessionId"], detail["userId"], detail["via"] = c.space, c.session, c.actor.UserID, c.via
	raw, _ := json.Marshal(detail)
	auditID, agent, target := h.store.id(), c.agent, "acp_agent"
	_ = h.deps.Gorm.WithContext(context.WithoutCancel(ctx)).Create(&models.SecurityAuditLog{
		ID: &auditID, TenantID: c.tenant, Action: action, ActorType: "agent", ActorID: &agent,
		TargetType: &target, TargetID: &id, DetailJSON: string(raw), CreatedAt: runtimeTimeString(h.store.now()),
	}).Error
}

// acpAgentTestScript starts the agent on two FIFOs, sends one ACP initialize
// and prints the first reply with id 1. It never sends session/new. POSIX sh,
// so it runs in any workspace image. timeout(1), when present, bounds the
// agent; the runner's exec timeout bounds the rest.
// Usage: sh -c SCRIPT _ REQUEST COMMAND env [NAME=VALUE...] COMMAND [ARGS...]
const acpAgentTestScript = `req=$1; cmd=$2; shift 2
command -v "$cmd" >/dev/null 2>&1 || { echo __ZAKURA_ACP_MISSING__; exit 127; }
dir=$(mktemp -d 2>/dev/null) || exit 4
trap 'rm -rf "$dir"' EXIT
mkfifo "$dir/in" "$dir/out" || exit 4
t=; command -v timeout >/dev/null 2>&1 && t="timeout 15"
$t "$@" <"$dir/in" >"$dir/out" 2>/dev/null &
pid=$!
exec 3>"$dir/in" 4<"$dir/out"
printf '%s\n' "$req" >&3
found=0
while IFS= read -r line <&4; do
  case $line in *'"id":1'*|*'"id": 1'*) printf '%s\n' "$line"; found=1; break;; esac
done
kill "$pid" 2>/dev/null
exec 3>&- 4<&-
[ "$found" = 1 ] || { echo __ZAKURA_ACP_NO_REPLY__; exit 3; }`

// acpAgentTestArgv builds the probe command line. Only non-secret variables
// are passed: the handshake needs no credentials.
func acpAgentTestArgv(setup acpSetup) []string {
	request, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": acpInitializeParams(false)})
	argv := []string{"sh", "-c", acpAgentTestScript, "zakura-acp-test", string(request), setup.Command, "env"}
	for _, name := range acpEnvNames(setup.Env) {
		if !acpSecretName(name) {
			argv = append(argv, name+"="+setup.Env[name])
		}
	}
	argv = append(argv, setup.Command)
	return append(argv, setup.Args...)
}

func (h *handler) testACPAgent(ctx context.Context, c acpAgentsCaller, s Space, cfg map[string]any, id string) (json.RawMessage, error) {
	setup, ok := parseACPConfig(acpMap(cfg)).Agents[strings.ToLower(id)]
	if id == "" || !ok {
		return nil, toolCoded(codeACPAgentNotFound, "没有 id 为 "+id+" 的 ACP 代理。")
	}
	if acpSetupIsCatalog(setup.ID) || strings.TrimSpace(setup.Command) == "" {
		return nil, toolCoded(codeACPAgentTestCustomOnly, "只能测试自定义命令代理。目录中的代理在 ACP 代理设置里检查。")
	}
	// The configuration was read above; nothing is locked while the command runs.
	probeCtx, cancel := context.WithTimeout(ctx, acpAgentTestTimeout)
	defer cancel()
	result := h.probeACPAgentInitialize(probeCtx, s, setup)
	result.At = runtimeTimeString(h.store.now())
	_ = h.updateACPAgentMeta(ctx, c.tenant, s.ID, func(meta map[string]acpAgentMeta) {
		entry := meta[setup.ID]
		entry.LastTest = &result
		meta[setup.ID] = entry
	})
	if !result.OK {
		return nil, toolCoded(result.Code, result.Message)
	}
	return builtinJSON(map[string]any{"id": setup.ID, "test": result})
}

func (h *handler) probeACPAgentInitialize(ctx context.Context, s Space, setup acpSetup) acpAgentTestRecord {
	argv := acpAgentTestArgv(setup)
	out, err := h.execInSpaceWorkspace(ctx, s, acpAgentTestTimeout.Milliseconds(), argv)
	stdout := ""
	if out != nil {
		stdout, _ = out["stdout"].(string)
	}
	timedOut := errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil
	return acpAgentTestFromOutput(setup.Command, stdout, err, timedOut)
}

// acpAgentTestFromOutput reads what acpAgentTestScript printed.
func acpAgentTestFromOutput(command, stdout string, err error, timedOut bool) acpAgentTestRecord {
	setup := acpSetup{Command: command}
	missing := toolCodedError{Code: codeACPAgentCommandMissing, Message: "容器里找不到命令 " + setup.Command + "。可以先用 shell_exec 安装它，再测试。"}
	notACP := toolCodedError{Code: codeACPAgentNotACP, Message: "命令 " + setup.Command + " 启动了，但没有回应 ACP 的 initialize 请求。确认它是 ACP 代理、启动参数正确。"}
	fail := func(e toolCodedError) acpAgentTestRecord { return acpAgentTestRecord{Code: e.Code, Message: e.Message} }
	switch {
	case strings.Contains(stdout, "__ZAKURA_ACP_MISSING__"):
		return fail(missing)
	case strings.Contains(stdout, "__ZAKURA_ACP_NO_REPLY__"):
		return fail(notACP)
	}
	for _, line := range strings.Split(stdout, "\n") {
		var reply struct {
			ID     any             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line)), &reply) != nil || fmt.Sprint(reply.ID) != "1" {
			continue
		}
		if reply.Error != nil {
			e := notACP
			e.Message = "initialize 返回错误：" + acpTruncate(reply.Error.Message, 300)
			return fail(e)
		}
		var result struct {
			ProtocolVersion   any            `json:"protocolVersion"`
			AgentCapabilities map[string]any `json:"agentCapabilities"`
			AuthMethods       []any          `json:"authMethods"`
			AgentInfo         struct {
				Name, Title, Version string
			} `json:"agentInfo"`
		}
		if json.Unmarshal(reply.Result, &result) != nil || result.ProtocolVersion == nil {
			return fail(notACP)
		}
		name := result.AgentInfo.Title
		if name == "" {
			name = result.AgentInfo.Name
		}
		return acpAgentTestRecord{OK: true, AgentName: name, AgentVersion: result.AgentInfo.Version, ProtocolVersion: result.ProtocolVersion, Capabilities: result.AgentCapabilities, AuthMethods: result.AuthMethods}
	}
	if err != nil {
		if timedOut {
			return fail(notACP)
		}
		return acpAgentTestRecord{Code: codeACPAgentTestFailed, Message: "无法在工作区容器里运行测试：" + acpTruncate(err.Error(), 300)}
	}
	return fail(notACP)
}

// execInSpaceWorkspace runs argv in the Space's workspace container, the
// same target probeSpaceACPCommand uses.
func (h *handler) execInSpaceWorkspace(ctx context.Context, s Space, timeoutMS int64, argv []string) (map[string]any, error) {
	runner, exec, err := h.acpSpaceRunner(ctx, s.TenantID, s.ID)
	if err != nil {
		return nil, err
	}
	if exec.workspace != nil {
		return h.workspaceInstanceExec(ctx, exec, "", timeoutMS, argv[0], argv[1:]...)
	}
	if s.WorkspaceKind == "host" {
		return nil, toolCoded(codeACPAgentContainerRequired, "这个空间的工作区直接运行在主机上。")
	}
	obs, err := h.observeSpaceWorkspace(ctx, s)
	if err != nil {
		return nil, err
	}
	if obs.Container.DockerID == "" || obs.Container.Status != "running" {
		return nil, errors.New("workspace container is not running")
	}
	result := map[string]any{}
	err = runner.call(ctx, "docker.exec", map[string]any{"id": obs.Container.DockerID, "command": argv, "workingDir": "/workspace"}, &result)
	return result, err
}

func acpAgentsToolDefinition() agentTool {
	return directBuiltinWithOutput("acp_agents", "Manage this Space's ACP agents (Claude Code, Codex, custom commands). action='list' shows every configured agent with kind (catalog/custom), enabled, createdBy, runsIn and the stored lastTest; it never shows credentials or env values. action='create' adds a custom command agent that runs inside the workspace container (install the CLI first, e.g. with shell_exec); 'update' and 'delete' change custom agents; 'test' starts the command in the container and checks the ACP initialize handshake. Catalog agents are read-only. Credentials cannot be set here: a person enters them in the ACP settings. A created agent is usable right away, e.g. with acp_task.", map[string]any{
		"action":      map[string]any{"type": "string", "enum": []string{"list", "create", "update", "delete", "test"}, "description": "Operation."},
		"id":          map[string]any{"type": "string", "description": "Agent id for update, delete and test. Optional for create (derived from name)."},
		"name":        map[string]any{"type": "string", "description": "Display name (1–80 characters)."},
		"description": map[string]any{"type": "string", "description": "What the agent is for (up to 500 characters)."},
		"command":     map[string]any{"type": "string", "description": "Executable name or path inside the workspace container, e.g. \"my-agent\" or \"/workspace/bin/agent\". Required for create."},
		"args":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Command arguments (up to 32). Replaces the stored list on update."},
		"env":         map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "Non-secret environment variables. Names ending in _KEY, _TOKEN, _SECRET or containing PASSWORD are refused. On update replaces the visible variables; credentials a person entered are kept."},
		"enabled":     map[string]any{"type": "boolean", "description": "Whether new chats may use the agent. Default true on create."},
	}, objectOutputSchema(map[string]any{
		"agents":  map[string]any{"type": "array", "description": "For list: configured agents.", "items": map[string]any{"type": "object"}},
		"id":      map[string]any{"type": "string", "description": "Agent id for create, update, delete and test."},
		"deleted": map[string]any{"type": "boolean", "description": "For delete."},
		"test":    map[string]any{"type": "object", "description": "For test: agentName, agentVersion, protocolVersion, capabilities, authMethods."},
	}), "action")
}

// getACPAgentMeta serves the agent-change marks to the settings page.
func (h *handler) getACPAgentMeta(w http.ResponseWriter, r *http.Request) {
	_, cfg, err := h.requestACPSpace(r)
	if err != nil {
		statusErr(w, err)
		return
	}
	meta := readACPAgentMeta(cfg)
	agents := parseACPConfig(acpMap(cfg)).Agents
	for id := range meta {
		if _, exists := agents[id]; !exists {
			delete(meta, id)
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	httpx.JSON(w, http.StatusOK, map[string]any{"agents": meta})
}

func (h *handler) registerSpaceACPAgentMeta(r chi.Router) {
	r.Get("/spaces/{spaceId}/acp/agent-meta", h.getACPAgentMeta)
}
