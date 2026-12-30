// SPDX-License-Identifier: AGPL-3.0-or-later

// Package perm is the tenant permission catalog and its evaluation.
//
// Owners, admins and platform admins hold every permission. Members start from
// the catalog defaults, then the tenant's member defaults
// (tenants.member_permissions_json), then their own overrides
// (tenant_memberships.permission_overrides_json). Managing members, roles,
// permissions and the team's login policy is never grantable: it stays a role
// check so nobody can grant themselves admin.
package perm

import (
	"encoding/json"
	"sort"
)

const (
	AgentsManage      = "agents.manage"
	PluginsManage     = "plugins.manage"
	ModelsManage      = "models.manage"
	SpacesManage      = "spaces.manage"
	SpacesDelete      = "spaces.delete"
	ComputersManage   = "computers.manage"
	AutomationsManage = "automations.manage"
	APIKeysManage     = "apikeys.manage"
	DevicesManage     = "devices.manage"
	NetworkManage     = "network.manage"
	UsageView         = "usage.view"
	AuditView         = "audit.view"
	ApprovalsManage   = "approvals.manage"
)

const (
	GroupAgents = "Agent 与插件"
	GroupSpaces = "空间与电脑"
	GroupTeam   = "团队与设备"
)

type Definition struct {
	Key               string `json:"key"`
	Label             string `json:"label"`
	Description       string `json:"description"`
	Group             string `json:"group"`
	DefaultForMembers bool   `json:"defaultForMembers"`
	DefaultForAgents  bool   `json:"defaultForAgents"`
}

// Catalog order is the bit order of Set; append new keys at the end.
var Catalog = []Definition{
	entry(AgentsManage, "管理 Agent", "新建、编辑和删除 Agent 与 Bot，配置 ACP 代理，登录和退出空间的 ACP 账号。", GroupAgents, true),
	entry(PluginsManage, "管理插件", "为空间和 Agent 配置技能、MCP、消息连接、联网搜索和记忆。", GroupAgents, true),
	entry(ModelsManage, "管理模型", "添加和修改模型服务商、模型与路由。", GroupAgents, true),
	entry(SpacesManage, "管理空间", "新建空间，修改空间设置和项目。", GroupSpaces, true),
	entry(SpacesDelete, "删除空间", "删除空间及其中的 Agent、对话和文件。", GroupSpaces, false),
	entry(ComputersManage, "管理电脑", "为空间添加和连接电脑，启动和停止工作区。", GroupSpaces, true),
	entry(AutomationsManage, "管理自动化", "新建、修改和删除例行任务。", GroupSpaces, true),
	entry(APIKeysManage, "管理 API 密钥", "新建和管理自己的 API 密钥。管理员可以管理所有人的密钥。", GroupTeam, true),
	entry(DevicesManage, "管理设备", "添加、更新和移除运行节点与设备。", GroupTeam, false),
	entry(NetworkManage, "管理网络", "修改网络与对外暴露设置。", GroupTeam, false),
	entry(UsageView, "查看用量", "查看团队的用量统计。", GroupTeam, false),
	entry(AuditView, "查看审计日志", "查看团队的安全审计日志。", GroupTeam, false),
	// Split from spaces.manage: approvals are the safety review for Agent tool
	// calls and were admin-only, so they stay off for members by default.
	entry(ApprovalsManage, "管理工具审批", "修改空间的工具审批规则和审批模型，允许例行任务跳过工具审批。", GroupSpaces, false),
}

// entry defines a catalog permission. Agents start like members, except that
// an Agent's key must not mint keys.
func entry(key, label, description, group string, member bool) Definition {
	return Definition{Key: key, Label: label, Description: description, Group: group, DefaultForMembers: member, DefaultForAgents: member && key != APIKeysManage}
}

var index = func() map[string]int {
	out := make(map[string]int, len(Catalog))
	for i, d := range Catalog {
		out[d.Key] = i
	}
	return out
}()

// Known reports whether key is in the catalog.
func Known(key string) bool { _, ok := index[key]; return ok }

// Lookup returns the catalog entry for key.
func Lookup(key string) (Definition, bool) {
	i, ok := index[key]
	if !ok {
		return Definition{}, false
	}
	return Catalog[i], true
}

// Set is a bit set over Catalog.
type Set uint32

// All holds every permission.
var All = func() Set {
	var s Set
	for i := range Catalog {
		s |= 1 << i
	}
	return s
}()

func (s Set) Has(key string) bool {
	i, ok := index[key]
	return ok && s&(1<<i) != 0
}

func (s Set) with(key string, on bool) Set {
	i, ok := index[key]
	if !ok {
		return s
	}
	if on {
		return s | 1<<i
	}
	return s &^ (1 << i)
}

// Map lists every catalog key with its value.
func (s Set) Map() map[string]bool {
	out := make(map[string]bool, len(Catalog))
	for _, d := range Catalog {
		out[d.Key] = s.Has(d.Key)
	}
	return out
}

// CatalogDefaults is the member default set before any tenant change.
func CatalogDefaults() Set {
	var s Set
	for _, d := range Catalog {
		s = s.with(d.Key, d.DefaultForMembers)
	}
	return s
}

// CatalogAgentDefaults is the Agent default set before any tenant change.
func CatalogAgentDefaults() Set {
	var s Set
	for _, d := range Catalog {
		s = s.with(d.Key, d.DefaultForAgents)
	}
	return s
}

// AgentDefaults applies the tenant's stored Agent defaults
// (tenants.agent_permissions_json) to the catalog Agent defaults.
func AgentDefaults(defaultsJSON string) Set {
	return applyStored(CatalogAgentDefaults(), defaultsJSON)
}

// EffectiveAgent is what keys bound to an Agent may do: the team's Agent
// defaults, then that Agent's overrides (agents.permission_overrides_json).
// It never depends on who created the key.
func EffectiveAgent(defaultsJSON, overridesJSON string) Set {
	s := AgentDefaults(defaultsJSON)
	for key, value := range Overrides(overridesJSON) {
		s = s.with(key, value == Allow)
	}
	return s
}

// AllRoles reports whether role (or platform admin) implies every permission.
func AllRoles(role string, platformAdmin bool) bool {
	return platformAdmin || role == "owner" || role == "admin"
}

// MemberDefaults applies the tenant's stored member defaults to the catalog
// defaults. Unknown keys and malformed JSON are ignored.
func MemberDefaults(defaultsJSON string) Set {
	return applyStored(CatalogDefaults(), defaultsJSON)
}

func applyStored(s Set, defaultsJSON string) Set {
	var stored map[string]bool
	if json.Unmarshal([]byte(defaultsJSON), &stored) == nil {
		for key, on := range stored {
			s = s.with(key, on)
		}
	}
	return s
}

const (
	Allow = "allow"
	Deny  = "deny"
)

// Overrides parses a membership's overrides, keeping known keys with a valid value.
func Overrides(raw string) map[string]string {
	out := map[string]string{}
	var stored map[string]string
	if json.Unmarshal([]byte(raw), &stored) == nil {
		for key, value := range stored {
			if Known(key) && (value == Allow || value == Deny) {
				out[key] = value
			}
		}
	}
	return out
}

// Effective is a principal's permission set. Only owner, admin and member are
// tenant roles; anything else gets nothing.
func Effective(role string, platformAdmin bool, defaultsJSON, overridesJSON string) Set {
	if AllRoles(role, platformAdmin) {
		return All
	}
	if role != "member" {
		return 0
	}
	s := MemberDefaults(defaultsJSON)
	for key, value := range Overrides(overridesJSON) {
		s = s.with(key, value == Allow)
	}
	return s
}

// Keys returns the catalog keys in catalog order.
func Keys() []string {
	out := make([]string, len(Catalog))
	for i, d := range Catalog {
		out[i] = d.Key
	}
	return out
}

// SortedKeys returns map keys sorted, for stable audit details.
func SortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for key := range m {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}
