// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
)

const acpManagedManifest = ".zakura-managed-files.json"
const acpManagedMax = 2 << 20

type acpManagedRecord struct {
	Version int                 `json:"version"`
	Files   map[string][]string `json:"files"`
	MAC     string              `json:"mac"`
}

type acpManagedFS struct {
	privateHome, requireReceipt, fresh bool
	binding                            *acpHomeBinding
	launch                             bool // full process launch, not a login or a receipt-only reconciliation
	shell                              *acpShellEligibility
	call                               func(context.Context, string, any, any) error
	space, home, scope, profile        string
	preflight                          bool // validate without changing the receipt or files
	login                              bool // a new sign-in must not replace an existing account

	privateCreate        bool
	secret               []byte
	onMutate             func(bool)
	capabilitiesVerified bool
	managedRead          bool
	shellV1              bool
	insecureMode         *bool
}

func (f acpManagedFS) markMutating(active bool) {
	if f.onMutate != nil {
		f.onMutate(active)
	}
}

func (f *acpManagedFS) verifyCapabilities(ctx context.Context) error {
	var info struct {
		Capabilities map[string]any `json:"capabilities"`
	}
	if err := f.call(ctx, "sys.info", map[string]any{"acpCapabilities": true}, &info); err != nil {
		return errors.New("cannot verify ACP filesystem safety capabilities")
	}
	f.privateHome = info.Capabilities["privateHomeV1"] == true
	f.privateCreate = info.Capabilities["privateCreateV1"] == true
	f.managedRead = info.Capabilities["managedReadV1"] == true
	f.shellV1 = info.Capabilities["acpShellV1"] == true
	if info.Capabilities["privateAtomicFS"] != true || info.Capabilities["filesystemNoFollowStat"] != true {
		return errors.New("runtime node requires an update for safe ACP authentication mode changes")
	}
	return nil
}

func acpManagedDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (f acpManagedFS) params(target string) map[string]any {
	return map[string]any{"spaceId": f.space, "path": strings.TrimPrefix(target, "/workspace")}
}

var errACPManagedConflict = errors.New("ACP HOME conflict. 已保留原登录，请重试登录。")
var errACPOAuthEnvConflict = errors.New("ACP native OAuth conflicts with an explicit API-key/provider environment override; remove the override in profile settings")

// Only known local conflicts may cross the terminal boundary. Runner errors can
// include commands or credentials and must retain the generic startup message.
func acpLoginStartMessage(err error, fallback string) string {
	var issue *acpHomeIssue
	if errors.As(err, &issue) {
		return issue.Error()
	}
	if errors.Is(err, errACPPrivateCreateRequired) {
		return errACPPrivateCreateRequired.Error()
	}
	for _, conflict := range []error{errACPManagedConflict, errACPOAuthEnvConflict} {
		if errors.Is(err, conflict) {
			return conflict.Error()
		}
	}
	return fallback
}

// Inspect each component rather than following a final or intermediate link.
// A profile writer lease is required by the caller; generic filesystem RPC is
// not a compare-and-swap transaction against unrelated external writers.
func (f acpManagedFS) inspect(ctx context.Context, target string) (runnerFSEntry, bool, error) {
	if target != path.Clean(target) || !strings.HasPrefix(target, f.home+"/") {
		return runnerFSEntry{}, false, errors.New("invalid ACP managed file path")
	}
	name := strings.TrimPrefix(target, f.home+"/")
	current := "/workspace"
	parts := strings.Split(strings.TrimPrefix(target, "/workspace/"), "/")
	for i, component := range parts {
		var listing struct {
			Entries []runnerFSEntry `json:"entries"`
		}
		if err := f.call(ctx, "host.fs.list", f.params(current), &listing); err != nil {
			return runnerFSEntry{}, false, f.readFailure(name)
		}
		found := false
		for _, entry := range listing.Entries {
			if entry.Name == component {
				found = true
				break
			}
		}
		if !found {
			return runnerFSEntry{}, false, nil
		}
		current = path.Join(current, component)
		params := f.params(current)
		params["noFollow"] = true
		var entry runnerFSEntry
		if err := f.call(ctx, "host.fs.stat", params, &entry); err != nil {
			return runnerFSEntry{}, false, f.readFailure(name)
		}
		if i < len(parts)-1 {
			if !entry.IsDir || !strings.HasPrefix(entry.Mode, "d") {
				return runnerFSEntry{}, false, f.conflict(name, "路径含链接或非目录组件")
			}
		} else {
			if entry.IsDir || !strings.HasPrefix(entry.Mode, "-") || entry.Size < 0 || entry.Size > acpManagedMax {
				return runnerFSEntry{}, false, f.conflict(name, "文件类型不安全或超出大小限制")
			}
			return entry, true, nil
		}
	}
	return runnerFSEntry{}, false, f.conflict(name, "文件类型不安全或超出大小限制")
}

func (f acpManagedFS) read(ctx context.Context, name string) ([]byte, bool, error) {
	if name != acpManagedManifest && !acpManagedName(name) {
		return nil, false, errors.New("invalid ACP managed file path")
	}
	target := f.home + "/" + name
	if f.managedRead {
		var reply struct {
			Exists *bool  `json:"exists"`
			Base64 string `json:"base64"`
			Mode   string `json:"mode"`
		}
		if err := f.call(ctx, "host.fs.managedRead", f.params(target), &reply); err != nil || reply.Exists == nil {
			if err != nil && strings.Contains(err.Error(), "unsafe or modified managed file") {
				return nil, false, f.conflict(name, "路径不安全、文件过大或读取时已变化")
			}
			return nil, false, f.readFailure(name)
		}
		if !*reply.Exists {
			return nil, false, nil
		}
		data, err := base64.StdEncoding.DecodeString(reply.Base64)
		if err != nil || len(data) > acpManagedMax || !strings.HasPrefix(reply.Mode, "-") {
			return nil, false, f.readFailure(name)
		}
		f.noteMode(reply.Mode)
		return data, true, nil
	}
	before, exists, err := f.inspect(ctx, target)
	if err != nil || !exists {
		return nil, exists, err
	}
	params := f.params(target)
	params["max"] = acpManagedMax
	var result struct {
		Content string `json:"content"`
	}
	if err := f.call(ctx, "host.fs.read", params, &result); err != nil {
		return nil, false, f.readFailure(name)
	}
	after, exists, err := f.inspect(ctx, target)
	if err != nil {
		return nil, false, err
	}
	if !exists || before.Mode != after.Mode || before.Size != after.Size || fmt.Sprint(before.ModTime) != fmt.Sprint(after.ModTime) || int64(len(result.Content)) != after.Size {
		return nil, false, f.conflict(name, "读取期间文件已变化")
	}
	f.noteMode(after.Mode)
	return []byte(result.Content), true, nil
}

func (f acpManagedFS) noteMode(mode string) {
	if f.insecureMode != nil && mode != "-rw-------" {
		*f.insecureMode = true
	}
}

func (f acpManagedFS) sign(record acpManagedRecord) string {
	record.MAC = ""
	raw, _ := json.Marshal(record)
	mac := hmac.New(sha256.New, f.secret)
	_, _ = mac.Write([]byte("acp-managed-files:" + f.scope + ":"))
	_, _ = mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

func (f acpManagedFS) write(ctx context.Context, name string, content []byte) error {
	f.markMutating(true)
	params := f.params(f.home + "/" + name)
	if err := f.call(ctx, "host.fs.mkdir", f.params(path.Dir(f.home+"/"+name)), nil); err != nil {
		return errors.New("cannot create ACP managed configuration directory")
	}
	params["content"], params["mode"], params["atomic"] = string(content), 0o600, true
	var ack map[string]any
	if err := f.call(ctx, "host.fs.write", params, &ack); err != nil {
		return errors.New("cannot save ACP managed configuration")
	}
	if gwInt(ack["mode"]) != 0o600 || ack["atomic"] != true {
		return errors.New("runtime node did not confirm secure credential write")
	}
	f.markMutating(false)
	return nil
}

func (f acpManagedFS) save(ctx context.Context, record acpManagedRecord) error {
	record.MAC = f.sign(record)
	raw, _ := json.Marshal(record)
	return f.write(ctx, acpManagedManifest, raw)
}

func acpManagedName(name string) bool {
	return name != "" && name != "." && name != acpManagedManifest && !strings.HasPrefix(name, "/") && path.Clean(name) == name && name != ".." && !strings.HasPrefix(name, "../") && !strings.ContainsAny(name, "\\\x00")
}

// An intent record precedes writes, allowing a retry after partial RPC failure
// without mistaking our new file for a user's untracked credential. A launch
// replaces only unchanged owned configuration in full. Never
// adopt a changed credential or infer ownership from a matching key.
func (f acpManagedFS) reconcile(ctx context.Context, setup acpSetup, files []acpRuntimeFile) error {
	f.profile = setup.ID
	setup.ID = acpAdapterID(setup.ID)
	if !f.capabilitiesVerified {
		if err := f.verifyCapabilities(ctx); err != nil {
			return err
		}
	}
	insecureMode := false
	f.insecureMode = &insecureMode
	record := acpManagedRecord{Version: 1, Files: map[string][]string{}}
	raw, exists, err := f.read(ctx, acpManagedManifest)
	if err != nil {
		return err
	}
	if f.requireReceipt && (!exists || insecureMode) || f.fresh && exists {
		return f.conflict(acpManagedManifest, "无法验证认证目录归属")
	}
	if exists {
		if json.Unmarshal(raw, &record) != nil || record.Version != 1 || record.Files == nil || len(record.Files) > 64 || !hmac.Equal([]byte(record.MAC), []byte(f.sign(record))) {
			return f.conflict(acpManagedManifest, "清单签名或格式无效")
		}
	}
	desired := map[string][]byte{}
	for _, file := range files {
		name := strings.TrimPrefix(file.Path, f.home+"/")
		if !strings.HasPrefix(file.Path, f.home+"/") || !acpManagedName(name) || len(file.Content) > acpManagedMax {
			return errors.New("invalid ACP runtime file path")
		}
		desired[name] = []byte(file.Content)
	}
	names := map[string]bool{}
	for name, hashes := range record.Files {
		if !acpManagedName(name) || len(hashes) == 0 || len(hashes) > 2 {
			return f.conflict(acpManagedManifest, "清单包含不安全的文件记录")
		}
		names[name] = true
	}
	for name := range desired {
		names[name] = true
	}
	native := setup.ModelProvider != "zakura" && (setup.SetupMode == "oauth" || setup.SetupMode == "self")
	if setup.ID == "grok" {
		names[".grok/auth.json"] = true
		names[".grok/config.toml"] = true
	}
	if native {
		// Unprovenanced legacy artifacts are never deleted or adopted. Inspect
		// only known generated locations; user OAuth and unrelated files survive.
		if setup.ID == "codex" {
			names[".codex/auth.json"], names[".codex/config.toml"], names[".codex/models-catalog.json"] = true, true, true
		}
		if agent, ok := acpRegistryAgentFor(setup.ID); ok {
			for name := range agent.Integration.Dotenv {
				names[strings.TrimPrefix(name, "/")] = true
			}
			for name := range agent.Integration.RuntimeFiles {
				names[strings.TrimPrefix(name, "/")] = true
			}
		}
	}
	ordered := make([]string, 0, len(names))
	for name := range names {
		if !acpManagedName(name) {
			return f.conflict(acpManagedManifest, "清单路径无效")
		}
		ordered = append(ordered, name)
	}
	sort.Strings(ordered)
	observed := map[string]string{}
	relinquished, markerOnly := false, false
	for _, name := range ordered {
		data, present, err := f.read(ctx, name)
		if err != nil {
			return err
		}
		if !present {
			continue
		}
		if f.fresh || f.requireReceipt && insecureMode {
			return f.conflict(name, "目录内容或权限发生变化")
		}
		digest := acpManagedDigest(data)
		observed[name] = digest
		if setup.ID == "grok" && name == ".grok/auth.json" {
			// Cached Grok accounts take precedence over keys. Never adopt or purge one.
			if !native || f.login {
				return f.conflict(name, "已有 Grok 登录，不能覆盖或与密钥混用")
			}
			if _, owned := record.Files[name]; owned {
				return f.conflict(name, "登录文件归属异常")
			}
			continue
		}
		content, replacing := desired[name]
		hashes, managed := record.Files[name]
		if managed && slices.Contains(hashes, digest) {
			continue
		}
		if f.login && name == ".codex/auth.json" {
			return f.conflict(name, "已有登录，请先检查账号或直接开始对话")
		}
		// A CLI can turn our empty native config into user settings. Relinquish
		// only a signed blank projection, never a modified key or provider file.
		blank := len(hashes) == 1 && hashes[0] == acpManagedDigest([]byte("\n"))
		if native && (!f.requireReceipt || strings.HasSuffix(name, "/auth.json")) && (!managed || blank) && (!replacing || strings.TrimSpace(string(content)) == "") && acpUnmanagedOAuthSafe(setup.ID, name, data) {
			delete(desired, name)
			delete(record.Files, name)
			relinquished = managed || relinquished
			continue
		}
		// Grok 1.0.24 appends this marker on first run. Permit an exact,
		// signed projection plus the marker for the same route only, read-only.
		if managed && setup.ID == "grok" && name == ".grok/config.toml" && len(record.Files) == 1 && len(hashes) == 1 {
			// Publication has no new projection. Verify the exact bytes before
			// the known suffix against the original signed file, not the CLI.
			original, marked := strings.CutSuffix(string(data), "\n[marketplace]\ndefault_skills_installs_purged = true\n")
			verifyOnly := f.preflight && f.requireReceipt && len(desired) == 0
			if marked && hashes[0] == acpManagedDigest([]byte(original)) && (verifyOnly || replacing && len(desired) == 1 && original == string(content)) {
				markerOnly = true
				continue
			}
		}
		if managed {
			return f.conflict(name, "文件已改动，与签名清单不符")
		}
		if native {
			return f.conflict(name, "未托管的文件可能覆盖原生登录或提供方设置")
		}
		return f.conflict(name, "文件不在签名清单中，不能覆盖")
	}
	// Key an empty shell by what the new process will see. In particular,
	// first writing a blank Codex config and rewriting it on the next launch
	// must have the same identity. Keep unowned OAuth/config digests too.
	if f.preflight || markerOnly {
		return nil
	}
	if f.shell != nil && f.shellV1 && f.managedRead {
		projected := map[string]string{}
		for name, digest := range observed {
			if _, managed := record.Files[name]; !managed {
				projected[name] = digest
			}
		}
		for name, content := range desired {
			projected[name] = acpManagedDigest(content)
		}
		encoded, _ := json.Marshal([]any{f.home, projected})
		f.shell.files = sha256.Sum256(encoded)
		f.shell.enabled = true
	}
	// A signed final receipt can be reused without rewriting the manifest.
	// Login checks need no writes; a new process must still get fresh files.
	unchanged := exists && !relinquished && !insecureMode && len(record.Files) == len(desired)
	for name, content := range desired {
		hashes := record.Files[name]
		if len(hashes) != 1 || hashes[0] != observed[name] || hashes[0] != acpManagedDigest(content) {
			unchanged = false
			break
		}
	}
	if unchanged && (!f.launch || len(desired) == 0) {
		return nil
	}
	intent := acpManagedRecord{Version: 1, Files: map[string][]string{}}
	for name := range record.Files {
		if digest := observed[name]; digest != "" {
			intent.Files[name] = []string{digest}
		}
	}
	for name, content := range desired {
		digest := acpManagedDigest(content)
		if old := observed[name]; old != "" && old != digest {
			intent.Files[name] = []string{old, digest}
		} else {
			intent.Files[name] = []string{digest}
		}
	}
	if len(intent.Files) == 0 && !exists && !f.fresh {
		return nil
	}
	if !unchanged {
		if err := f.save(ctx, intent); err != nil {
			return err
		}
	}
	final := acpManagedRecord{Version: 1, Files: map[string][]string{}}
	for _, name := range ordered {
		_, managed := intent.Files[name]
		if !managed {
			continue
		}
		data, present, err := f.read(ctx, name)
		if err != nil {
			return err
		}
		if (present && acpManagedDigest(data) != observed[name]) || (!present && observed[name] != "") {
			return f.conflict(name, "写入前文件已变化")
		}
		if content, keep := desired[name]; keep {
			if err := f.write(ctx, name, content); err != nil {
				return err
			}
			final.Files[name] = []string{acpManagedDigest(content)}
		} else if present {
			f.markMutating(true)
			if err := f.call(ctx, "host.fs.remove", f.params(f.home+"/"+name), nil); err != nil {
				return errors.New("cannot clear previous managed ACP authentication configuration")
			}
			f.markMutating(false)
		}
	}
	if !unchanged {
		if err := f.save(ctx, final); err != nil {
			return err
		}
	}
	return nil
}

func acpUnmanagedOAuthSafe(profile, name string, data []byte) bool {
	if (profile == "codex" || profile == "grok") && name == "."+profile+"/config.toml" {
		return acpNativeSettingsSafe(data)
	}
	if profile != "codex" {
		return false
	}
	if name == ".codex/auth.json" {
		var auth map[string]json.RawMessage
		if json.Unmarshal(data, &auth) != nil {
			return false
		}
		key := strings.TrimSpace(string(auth["OPENAI_API_KEY"]))
		var tokens struct {
			Access string `json:"access_token"`
		}
		return (key == "" || key == "null" || key == `""`) && json.Unmarshal(auth["tokens"], &tokens) == nil && strings.TrimSpace(tokens.Access) != ""
	}
	return false
}
