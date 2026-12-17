"use client";

import { api } from "@/lib/api";
import type {
  SkillAutoUpdateStatus,
  SkillCacheStatus,
  SkillInstallResult as SharedSkillInstallResult,
  SkillRecord as SharedSkillRecord,
  SkillRepoSummary,
  SkillResolveResult,
  SkillSearchItem,
  SkillSearchPage,
  SkillStoreId,
  SkillStoreMeta,
  SkillTokenInfo,
  SkillTokenProvider,
  SkillTokenScope,
  SkillUpdateSummary,
} from "@zakura/shared";

export { DEFAULT_SKILL_STORE, SKILL_STORES } from "@zakura/shared";

function skillsPath(spaceId?: string): string {
  return spaceId ? `/api/spaces/${encodeURIComponent(spaceId)}/skills` : "/api/skills";
}

export type SkillRecord = SharedSkillRecord & {
  enabled?: boolean;
  spaceEnabled?: boolean;
  installationId?: string;
  installScope?: "tenant" | "space" | "agent";
  ownerAgentId?: string;
  globalInstalled?: boolean;
};

export type {
  SkillAutoUpdateStatus,
  SkillCacheStatus,
  SkillRepoSummary,
  SkillResolveResult,
  SkillSearchItem,
  SkillSearchPage,
  SkillStoreId,
  SkillStoreMeta,
  SkillTokenInfo,
  SkillTokenProvider,
  SkillTokenScope,
  SkillUpdateSummary,
};

export type BuiltinSkillMeta = {
  name: string;
  title: string;
  description: string;
  recommended: boolean;
  requires: Array<"computer" | "browser" | "memory" | "web">;
  tags: string[];
};

export type SkillFileContent = {
  path: string;
  content: string;
  encoding: "utf8" | "base64";
  size: number;
};

export const SKILL_STORE_LABEL: Record<SkillStoreId, string> = {
  builtin: "内置技能",
  curated: "官方仓库",
  "skills-sh": "skills.sh",
  github: "GitHub",
};

export async function fetchSkillStores(spaceId?: string): Promise<{
  stores: SkillStoreMeta[];
  builtin: BuiltinSkillMeta[];
}> {
  return api(`${skillsPath(spaceId)}/stores`, { cacheTtlMs: 60_000 });
}

/** 单商店检索：分页与总数都属于该商店 */
export async function searchSkills(
  query: string,
  store: SkillStoreId,
  opts: {
    repo?: string;
    offset?: number;
    limit?: number;
    spaceId?: string;
    agentId?: string;
  } = {},
): Promise<SkillSearchPage> {
  const params = new URLSearchParams({ q: query, store });
  if (opts.repo) params.set("repo", opts.repo);
  if (opts.offset) params.set("offset", String(opts.offset));
  if (opts.limit) params.set("limit", String(opts.limit));
  if (opts.agentId) params.set("agentId", opts.agentId);
  return api(
    `${skillsPath(opts.agentId ? undefined : opts.spaceId)}/search?${params.toString()}`,
    { cacheTtlMs: 15_000 },
  );
}

/** 服务端已同步的技能仓库（商店入口） */
export async function listSkillRepos(spaceId?: string): Promise<SkillRepoSummary[]> {
  const res = await api<{ repos: SkillRepoSummary[] }>(`${skillsPath(spaceId)}/repos`, {
    cacheTtlMs: 30_000,
  });
  return res.repos;
}

export async function syncSkillRepo(slug: string): Promise<SkillRepoSummary> {
  const res = await api<{ repo: SkillRepoSummary }>(
    `/api/skills/repos/${slug}/sync`,
    { method: "POST" },
  );
  return res.repo;
}

export async function fetchSkillCacheStatus(): Promise<SkillCacheStatus> {
  return api("/api/skills/cache");
}

export async function fetchSkillAutoUpdate(): Promise<SkillAutoUpdateStatus> {
  return api("/api/skills/auto-update");
}

/** 单个第三方技能的自动更新开关 */
export async function setSkillItemAutoUpdate(
  skillId: string,
  enabled: boolean,
  spaceId?: string,
): Promise<SkillRecord> {
  const res = await api<{ skill: SkillRecord }>(`${skillsPath(spaceId)}/${encodeURIComponent(skillId)}/auto-update`, {
    method: "PATCH",
    json: { enabled },
  });
  return res.skill;
}

/** 立即探一遍上游并把有新版本的技能更新掉 */
export async function checkSkillUpdates(): Promise<{
  result: SkillUpdateSummary;
  status: SkillAutoUpdateStatus;
}> {
  return api("/api/skills/check-updates", { method: "POST" });
}

export async function listSkillTokens(): Promise<{
  tokens: SkillTokenInfo[];
  canManagePlatform: boolean;
}> {
  return api("/api/skills/tokens");
}

export async function saveSkillToken(body: {
  provider: SkillTokenProvider;
  token: string;
  scope: SkillTokenScope;
  label?: string;
}): Promise<SkillTokenInfo> {
  const res = await api<{ token: SkillTokenInfo }>(
    `/api/skills/tokens/${body.provider}`,
    { method: "PUT", json: body },
  );
  return res.token;
}

export async function deleteSkillToken(
  provider: SkillTokenProvider,
  scope: SkillTokenScope,
): Promise<void> {
  await api(`/api/skills/tokens/${provider}?scope=${scope}`, { method: "DELETE" });
}

export async function resolveSkillSource(
  source: string,
  spaceId?: string,
  agentId?: string,
): Promise<SkillResolveResult> {
  return api(`${skillsPath(agentId ? undefined : spaceId)}/resolve`, {
    method: "POST",
    json: agentId ? { source, agentId } : { source },
  });
}

export async function listSkills(spaceId?: string): Promise<SkillRecord[]> {
  const res = await api<{ skills: SkillRecord[] }>(skillsPath(spaceId), {
    cacheTtlMs: false,
  });
  return res.skills ?? [];
}

/** 团队全局已安装技能（带后端未热重载时的安全回退过滤） */
export async function listGlobalSkills(): Promise<SkillRecord[]> {
  const res = await api<{ skills?: SkillRecord[] }>("/api/skills?installed=1", {
    cacheTtlMs: false,
  });
  const list = res.skills ?? [];
  return list.filter((s) => {
    if (
      s.globalInstalled === false ||
      s.installScope === "space" ||
      s.installScope === "agent" ||
      Boolean(s.ownerAgentId)
    ) {
      return false;
    }
    if (s.globalInstalled === true || s.installScope === "tenant") return true;
    if (s.builtin && s.enabled) return true;
    return typeof s.enabled === "boolean";
  });
}

export async function patchGlobalSkill(
  skillId: string,
  patch: { enabled?: boolean; autoUpdate?: boolean },
): Promise<SkillRecord | undefined> {
  const res = await api<{ skill?: SkillRecord }>(
    `/api/skills/${encodeURIComponent(skillId)}`,
    {
      method: "PATCH",
      json: patch,
    },
  );
  return res.skill;
}

export async function setGlobalSkillEnabled(
  skillId: string,
  enabled: boolean,
): Promise<SkillRecord | undefined> {
  return patchGlobalSkill(skillId, { enabled });
}

export async function readGlobalSkillMarkdown(skillId: string): Promise<string> {
  const res = await getSkill(skillId);
  const md =
    res.files?.find((f) => f.path === "SKILL.md") ??
    res.files?.find((f) => f.path.toLowerCase().endsWith("skill.md"));
  return md?.content ?? "";
}

export async function listSpaceSkills(
  spaceId: string,
): Promise<{ skills: SkillRecord[]; unregistered: string[] }> {
  const res = await api<{ skills?: SkillRecord[]; unregistered?: string[] }>(
    skillsPath(spaceId),
    { cacheTtlMs: false },
  );
  return {
    skills: (res.skills ?? []).filter(
      (s) =>
        s.installScope !== "tenant" &&
        !s.globalInstalled &&
        s.installScope !== "agent" &&
        !s.ownerAgentId,
    ),
    unregistered: res.unregistered ?? [],
  };
}

export async function listAgentSkills(agentId: string): Promise<SkillRecord[]> {
  const res = await api<{ skills?: SkillRecord[] }>(
    `/api/agents/${encodeURIComponent(agentId)}/skills`,
    { cacheTtlMs: false },
  );
  return (res.skills ?? []).filter(
    (s) => s.installScope === "agent" || Boolean(s.ownerAgentId),
  );
}

export async function patchAgentSkill(
  agentId: string,
  skillId: string,
  patch: { enabled?: boolean; autoUpdate?: boolean },
): Promise<SkillRecord | undefined> {
  const res = await api<{ skill?: SkillRecord }>(
    `/api/agents/${encodeURIComponent(agentId)}/skills/${encodeURIComponent(skillId)}`,
    {
      method: "PATCH",
      json: patch,
    },
  );
  return res.skill;
}

export async function setAgentSkillEnabled(
  agentId: string,
  skillId: string,
  enabled: boolean,
): Promise<SkillRecord | undefined> {
  return patchAgentSkill(agentId, skillId, { enabled });
}

export async function deleteAgentSkill(
  agentId: string,
  skillId: string,
): Promise<void> {
  await api(
    `/api/agents/${encodeURIComponent(agentId)}/skills/${encodeURIComponent(skillId)}`,
    { method: "DELETE" },
  );
}

export async function readAgentSkillFile(
  agentId: string,
  skillId: string,
  path = "SKILL.md",
): Promise<{ path: string; content: string }> {
  const qs = `?path=${encodeURIComponent(path)}`;
  return api<{ path: string; content: string }>(
    `/api/agents/${encodeURIComponent(agentId)}/skills/${encodeURIComponent(skillId)}/file${qs}`,
  );
}

export async function updateAgentSkill(
  agentId: string,
  skillId: string,
): Promise<SkillRecord> {
  const res = await api<{ skill: SkillRecord }>(
    `/api/agents/${encodeURIComponent(agentId)}/skills/${encodeURIComponent(skillId)}/update`,
    { method: "POST" },
  );
  return res.skill;
}

export async function setSpaceSkillEnabled(
  spaceId: string,
  skillId: string,
  enabled: boolean,
): Promise<SkillRecord | undefined> {
  const res = await api<{ skill?: SkillRecord }>(
    `${skillsPath(spaceId)}/${encodeURIComponent(skillId)}`,
    {
      method: "PATCH",
      json: { enabled },
    },
  );
  return res.skill;
}

export async function readSpaceSkillFile(
  spaceId: string,
  skillId: string,
  path = "SKILL.md",
): Promise<{ path: string; content: string }> {
  const qs = `?path=${encodeURIComponent(path)}`;
  return api<{ path: string; content: string }>(
    `${skillsPath(spaceId)}/${encodeURIComponent(skillId)}/file${qs}`,
  );
}

export async function getSkill(
  id: string,
  spaceId?: string,
): Promise<{ skill: SkillRecord; files: SkillFileContent[] }> {
  return api(`${skillsPath(spaceId)}/${encodeURIComponent(id)}`);
}

export type SkillInstallResult = {
  skills: SkillRecord[];
  installs?: SharedSkillInstallResult["installs"];
  warnings: string[];
};

export async function installSkill(body: {
  spaceId?: string;
  agentId?: string;
  scope?: "tenant" | "space" | "agent";
  source: string;
  names?: string[];
}): Promise<SkillInstallResult> {
  const { spaceId, agentId, scope, source, names } = body;
  if (scope === "agent" || (agentId && scope !== "tenant" && scope !== "space")) {
    if (!agentId) {
      throw new Error("缺少目标 Agent");
    }
    return api<SkillInstallResult>(
      `/api/agents/${encodeURIComponent(agentId)}/skills/install`,
      {
        method: "POST",
        json: { source, names },
      },
    );
  }
  if (scope === "tenant" || !spaceId) {
    return api<SkillInstallResult>("/api/skills/install", {
      method: "POST",
      json: { scope: "tenant", source, names },
    });
  }
  return api<SkillInstallResult>(
    `/api/spaces/${encodeURIComponent(spaceId)}/skills/install`,
    {
      method: "POST",
      json: { source, names },
    },
  );
}

export async function updateSkill(id: string, spaceId?: string): Promise<SkillRecord> {
  const res = await api<{ skill: SkillRecord }>(
    `${skillsPath(spaceId)}/${encodeURIComponent(id)}/update`,
    { method: "POST" },
  );
  return res.skill;
}

export async function deleteSkill(id: string, spaceId?: string): Promise<void> {
  await api(`${skillsPath(spaceId)}/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export async function registerSpaceSkill(spaceId: string, workspacePath: string): Promise<void> {
  await api(`${skillsPath(spaceId)}/register`, { method: "POST", json: { workspacePath } });
}

/** 数字缩写：1234 → 1.2k */
export function formatCount(n?: number): string | null {
  if (typeof n !== "number" || !Number.isFinite(n)) return null;
  if (n < 1000) return String(n);
  if (n < 1_000_000) return `${(n / 1000).toFixed(n < 10_000 ? 1 : 0)}k`;
  return `${(n / 1_000_000).toFixed(1)}M`;
}

export function formatBytes(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

/** 相对时间：刚刚 / 12 分钟前 / 3 小时前 / 2 天前 */
export function formatRelative(iso: string | null | undefined, fallback = "从未"): string {
  if (!iso) return fallback;
  const ms = Date.now() - new Date(iso).getTime();
  if (!Number.isFinite(ms)) return fallback;
  if (ms < 60_000) return "刚刚";
  const mins = Math.round(ms / 60_000);
  if (mins < 60) return `${mins} 分钟前`;
  const hours = Math.round(mins / 60);
  if (hours < 24) return `${hours} 小时前`;
  return `${Math.round(hours / 24)} 天前`;
}

/** 去掉 SKILL.md 的 YAML frontmatter，只保留正文用于渲染 */
export function parseSkillBody(markdown: string): string {
  const match = /^﻿?---[ \t]*\r?\n[\s\S]*?\r?\n---[ \t]*(?:\r?\n|$)/.exec(markdown);
  return match ? markdown.slice(match[0].length).replace(/^\s*\n/, "") : markdown;
}
