"use client";

import { useCallback, useEffect, useId, useState } from "react";
import { LayoutGroup, motion } from "framer-motion";
import { toast } from "sonner";
import {
  ArrowRight,
  FolderPlus,
  Loader2,
  Plus,
  RefreshCw,
  Trash2,
} from "lucide-react";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { api } from "@/lib/api";
import {
  fromHttpUrl,
  fromStdioPackage,
  slugifyMcpName,
  type McpAuthMode,
  type UnifiedMcpConfig,
} from "@/lib/mcp-config";
import type { PluginScope } from "@/lib/plugins";
import {
  checkSkillUpdates,
  deleteSkillToken,
  formatRelative,
  listSkillRepos,
  listSkillTokens,
  registerSpaceSkill,
  saveSkillToken,
  syncSkillRepo,
  type SkillRepoSummary,
  type SkillTokenInfo,
  type SkillTokenScope,
} from "@/lib/skills";
import { spring } from "@/lib/springs";
import { cn } from "@/lib/utils";

type AddTab = "mcp" | "skill" | "workspace";
type McpCustomMode = "http" | "stdio" | "json";

const AUTH_ITEMS: Array<{ value: McpAuthMode; label: string }> = [
  { value: "none", label: "无鉴权" },
  { value: "oauth", label: "OAuth 授权" },
  { value: "apiKey", label: "API Key / Bearer 令牌" },
];

const PKG_ITEMS = [
  { value: "npm", label: "npm (npx)" },
  { value: "pypi", label: "PyPI (uvx)" },
];

function parseMcpServersJson(raw: string): UnifiedMcpConfig[] {
  const parsed = JSON.parse(raw) as Record<string, unknown>;
  const root =
    parsed.mcpServers && typeof parsed.mcpServers === "object"
      ? (parsed.mcpServers as Record<string, unknown>)
      : parsed;

  const out: UnifiedMcpConfig[] = [];
  for (const [key, entry] of Object.entries(root)) {
    if (!entry || typeof entry !== "object") continue;
    const obj = entry as Record<string, unknown>;
    if (typeof obj.url === "string" && obj.url.trim()) {
      const headers =
        obj.headers && typeof obj.headers === "object"
          ? (obj.headers as Record<string, unknown>)
          : undefined;
      let auth: McpAuthMode = "none";
      let apiKey: string | undefined;
      let headerName = "Authorization";
      if (headers) {
        for (const [hk, hv] of Object.entries(headers)) {
          if (typeof hv === "string" && hv.trim()) {
            auth = "apiKey";
            headerName = hk;
            apiKey = hv.replace(/^Bearer\s+/i, "").trim();
            break;
          }
        }
      }
      out.push(
        fromHttpUrl({
          mcpUrl: obj.url.trim(),
          name: key,
          auth,
          apiKey,
          headerName,
        }),
      );
    } else if (typeof obj.command === "string" && obj.command.trim()) {
      const args = Array.isArray(obj.args)
        ? obj.args.filter((a): a is string => typeof a === "string")
        : [];
      const env: Record<string, string> = {};
      if (obj.env && typeof obj.env === "object") {
        for (const [ek, ev] of Object.entries(obj.env as Record<string, unknown>)) {
          if (typeof ev === "string") env[ek] = ev;
        }
      }
      const cmd = obj.command.trim();
      out.push({
        id: `custom:json:${slugifyMcpName(key)}`,
        name: key,
        kind: "stdio",
        auth: "none",
        command: cmd,
        args,
        env,
        packageManager:
          cmd === "uvx" ? "pypi" : cmd === "docker" ? "oci" : "npm",
        source: "custom",
      });
    }
  }
  return out;
}

export function PluginsCustomAddDialog({
  open,
  onOpenChange,
  scope,
  scopeLabel,
  defaultTab = "mcp",
  unregisteredSkillDirs = [],
  onStartMcpInstall,
  onStartSkillInstall,
  onRegisteredWorkspaceSkill,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  scope: PluginScope;
  scopeLabel: string;
  defaultTab?: AddTab;
  unregisteredSkillDirs?: string[];
  onStartMcpInstall: (config: UnifiedMcpConfig) => void;
  onStartSkillInstall: (source: string) => void;
  onRegisteredWorkspaceSkill: () => void;
}) {
  const tabGroupId = useId();
  const [tab, setTab] = useState<AddTab>(defaultTab);
  const [mcpMode, setMcpMode] = useState<McpCustomMode>("http");

  const [httpUrl, setHttpUrl] = useState("");
  const [httpName, setHttpName] = useState("");
  const [httpAuth, setHttpAuth] = useState<McpAuthMode>("none");
  const [httpKey, setHttpKey] = useState("");

  const [stdioMgr, setStdioMgr] = useState<"npm" | "pypi">("npm");
  const [stdioPkg, setStdioPkg] = useState("");
  const [stdioArgs, setStdioArgs] = useState("");
  const [stdioName, setStdioName] = useState("");

  const [jsonSnippet, setJsonSnippet] = useState("");
  const [skillSource, setSkillSource] = useState("");

  const [workspaceDir, setWorkspaceDir] = useState("");
  const [registering, setRegistering] = useState(false);

  const allowStdioMcp = scope.kind !== "tenant";
  const allowWorkspaceDir = scope.kind === "space";

  useEffect(() => {
    if (!open) return;
    if (defaultTab === "workspace" && !allowWorkspaceDir) {
      setTab("mcp");
    } else {
      setTab(defaultTab);
    }
    if (!allowStdioMcp && mcpMode === "stdio") {
      setMcpMode("http");
    }
  }, [open, defaultTab, allowWorkspaceDir, allowStdioMcp, mcpMode]);

  useEffect(() => {
    if (!allowWorkspaceDir && tab === "workspace") {
      setTab("mcp");
    }
    if (!allowStdioMcp && mcpMode === "stdio") {
      setMcpMode("http");
    }
  }, [allowWorkspaceDir, allowStdioMcp, tab, mcpMode]);

  const tabs: Array<{ id: AddTab; label: string }> = [
    { id: "mcp", label: "自定义 MCP" },
    { id: "skill", label: "命令或链接装技能" },
    ...(allowWorkspaceDir
      ? ([{ id: "workspace", label: "登记工作区目录" }] as const)
      : []),
  ];

  const mcpModes: ReadonlyArray<{ id: McpCustomMode; label: string }> =
    allowStdioMcp
      ? [
          { id: "http", label: "远程 HTTP" },
          { id: "stdio", label: "Stdio 包" },
          { id: "json", label: "JSON 配置" },
        ]
      : [
          { id: "http", label: "远程 HTTP" },
          { id: "json", label: "JSON (HTTP)" },
        ];

  function submitMcp() {
    if (mcpMode === "http") {
      if (!httpUrl.trim()) {
        toast.error("请填写远程 MCP 地址");
        return;
      }
      const base = fromHttpUrl({
        mcpUrl: httpUrl.trim(),
        name: httpName.trim() || undefined,
        auth: httpAuth,
        apiKey: httpAuth === "apiKey" ? httpKey.trim() : undefined,
      });
      const cfg: UnifiedMcpConfig =
        httpAuth === "oauth"
          ? {
              ...base,
              oauth: {
                tier: "A",
                strategies: ["dcr", "pre_registered", "byo"],
                allowPatFallback: true,
              },
            }
          : base;
      onOpenChange(false);
      onStartMcpInstall(cfg);
      return;
    }

    if (mcpMode === "stdio") {
      if (!allowStdioMcp) {
        toast.error("Stdio 本地容器服务需切换至具体 Space 或 Agent 安装");
        return;
      }
      if (!stdioPkg.trim()) {
        toast.error("请填写包名");
        return;
      }
      const extraArgs = stdioArgs
        .trim()
        .split(/\s+/)
        .filter(Boolean);
      const cfg = fromStdioPackage({
        name: stdioName.trim() || undefined,
        packageName: stdioPkg.trim(),
        packageManager: stdioMgr,
        extraArgs,
      });
      onOpenChange(false);
      onStartMcpInstall(cfg);
      return;
    }

    try {
      const configs = parseMcpServersJson(jsonSnippet.trim());
      if (!configs.length) {
        toast.error("未在 JSON 中识别到有效的 mcpServers 条目");
        return;
      }
      const allowedConfigs = allowStdioMcp
        ? configs
        : configs.filter((c) => c.kind === "http");
      if (!allowedConfigs.length) {
        toast.error(
          "团队全局仅支持远程 HTTP MCP；Stdio 本地容器服务请切换至具体 Space 或 Agent 安装",
        );
        return;
      }
      onOpenChange(false);
      onStartMcpInstall(allowedConfigs[0]!);
      if (allowedConfigs.length > 1) {
        toast.message(
          `已载入「${allowedConfigs[0]!.name}」（共识别 ${allowedConfigs.length} 项）`,
        );
      }
    } catch {
      toast.error("JSON 格式有误，请粘贴标准的 mcpServers 配置");
    }
  }

  function submitSkill() {
    if (!skillSource.trim()) return;
    const src = skillSource.trim();
    onOpenChange(false);
    onStartSkillInstall(src);
  }

  async function submitWorkspacePath(targetPath: string) {
    if (scope.kind !== "space" || !targetPath.trim()) return;
    setRegistering(true);
    try {
      await registerSpaceSkill(scope.spaceId, targetPath.trim());
      toast.success(`已登记工作区技能目录 ${targetPath.trim()}`);
      setWorkspaceDir("");
      onRegisteredWorkspaceSkill();
      onOpenChange(false);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setRegistering(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>添加自定义插件</DialogTitle>
          <DialogDescription className="text-xs">
            当前目标范围：{scopeLabel}
          </DialogDescription>
        </DialogHeader>

        <LayoutGroup id={tabGroupId}>
          <div className="inline-flex w-full items-center gap-0.5 rounded-xl bg-surface-2 p-1 dark:bg-surface-3">
            {tabs.map((t) => {
              const active = tab === t.id;
              return (
                <button
                  key={t.id}
                  type="button"
                  onClick={() => setTab(t.id)}
                  className={cn(
                    "relative flex-1 rounded-lg px-2.5 py-1.5 text-xs font-medium transition-colors",
                    active
                      ? "text-foreground"
                      : "text-muted-foreground hover:text-foreground",
                  )}
                >
                  {active ? (
                    <motion.span
                      layoutId="custom-add-tab-pill"
                      transition={spring.moderate}
                      className="pointer-events-none absolute inset-0 rounded-lg bg-card shadow-surface-2"
                    />
                  ) : null}
                  <span className="relative z-[1]">{t.label}</span>
                </button>
              );
            })}
          </div>
        </LayoutGroup>

        {tab === "mcp" ? (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-1.5">
                {mcpModes.map((m) => (
                  <button
                    key={m.id}
                    type="button"
                    onClick={() => setMcpMode(m.id)}
                    className={cn(
                      "rounded-lg px-2.5 py-1 text-xs transition-colors",
                      mcpMode === m.id
                        ? "bg-selected font-medium text-foreground"
                        : "text-muted-foreground hover:bg-surface-2 hover:text-foreground",
                    )}
                  >
                    {m.label}
                  </button>
                ))}
              </div>
              {!allowStdioMcp ? (
                <span className="text-[11px] text-muted-foreground">
                  Stdio 服务需切换至 Space 或 Agent 安装
                </span>
              ) : null}
            </div>

            {mcpMode === "http" ? (
              <div className="space-y-2.5">
                <div className="space-y-1">
                  <Label className="text-xs">MCP 服务地址</Label>
                  <Input
                    value={httpUrl}
                    onChange={(e) => setHttpUrl(e.target.value)}
                    placeholder="https://mcp.example.com/mcp"
                    className="font-mono text-xs"
                  />
                </div>
                <div className="grid gap-2.5 sm:grid-cols-2">
                  <div className="space-y-1">
                    <Label className="text-xs">显示名称（可选）</Label>
                    <Input
                      value={httpName}
                      onChange={(e) => setHttpName(e.target.value)}
                      placeholder="自动从域名提取"
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">认证方式</Label>
                    <Select
                      value={httpAuth}
                      onValueChange={(v) => {
                        if (v === "none" || v === "oauth" || v === "apiKey") {
                          setHttpAuth(v);
                        }
                      }}
                      items={AUTH_ITEMS}
                    >
                      <SelectTrigger className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {AUTH_ITEMS.map((a) => (
                          <SelectItem key={a.value} value={a.value}>
                            {a.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                </div>
                {httpAuth === "apiKey" ? (
                  <div className="space-y-1">
                    <Label className="text-xs">访问令牌</Label>
                    <Input
                      type="password"
                      value={httpKey}
                      onChange={(e) => setHttpKey(e.target.value)}
                      placeholder="Bearer Token 或 API Key"
                    />
                  </div>
                ) : null}
              </div>
            ) : mcpMode === "stdio" ? (
              <div className="space-y-2.5">
                <div className="grid gap-2.5 sm:grid-cols-[140px_1fr]">
                  <div className="space-y-1">
                    <Label className="text-xs">运行器</Label>
                    <Select
                      value={stdioMgr}
                      onValueChange={(v) => {
                        if (v === "npm" || v === "pypi") setStdioMgr(v);
                      }}
                      items={PKG_ITEMS}
                    >
                      <SelectTrigger className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {PKG_ITEMS.map((p) => (
                          <SelectItem key={p.value} value={p.value}>
                            {p.label}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">包名</Label>
                    <Input
                      value={stdioPkg}
                      onChange={(e) => setStdioPkg(e.target.value)}
                      placeholder={
                        stdioMgr === "npm"
                          ? "@modelcontextprotocol/server-filesystem"
                          : "markitdown-mcp"
                      }
                      className="font-mono text-xs"
                    />
                  </div>
                </div>
                <div className="grid gap-2.5 sm:grid-cols-2">
                  <div className="space-y-1">
                    <Label className="text-xs">附加参数（可选）</Label>
                    <Input
                      value={stdioArgs}
                      onChange={(e) => setStdioArgs(e.target.value)}
                      placeholder="/data"
                      className="font-mono text-xs"
                    />
                  </div>
                  <div className="space-y-1">
                    <Label className="text-xs">显示名称（可选）</Label>
                    <Input
                      value={stdioName}
                      onChange={(e) => setStdioName(e.target.value)}
                      placeholder="默认取包名"
                    />
                  </div>
                </div>
              </div>
            ) : (
              <div className="space-y-1.5">
                <Label className="text-xs">粘贴 mcpServers JSON</Label>
                <Textarea
                  rows={5}
                  value={jsonSnippet}
                  onChange={(e) => setJsonSnippet(e.target.value)}
                  placeholder={`{\n  "mcpServers": {\n    "example": { "url": "https://..." }\n  }\n}`}
                  className="font-mono text-xs"
                />
              </div>
            )}

            <DialogFooter>
              <Button variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
                取消
              </Button>
              <Button size="sm" onClick={submitMcp}>
                下一步
                <ArrowRight className="size-3.5" />
              </Button>
            </DialogFooter>
          </div>
        ) : tab === "skill" ? (
          <div className="space-y-3">
            <div className="space-y-1.5">
              <Label className="text-xs">技能安装命令、GitHub 仓库或链接</Label>
              <Textarea
                rows={3}
                value={skillSource}
                onChange={(e) => setSkillSource(e.target.value)}
                placeholder="npx skills add vercel-labs/agent-skills --skill frontend-design"
                className="font-mono text-xs"
                onKeyDown={(e) => {
                  if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                    e.preventDefault();
                    submitSkill();
                  }
                }}
              />
              <p className="text-[11px] text-muted-foreground">
                支持 `npx skills add`、`owner/repo`、GitHub 子目录 URL 或技能直链。
              </p>
            </div>
            <DialogFooter>
              <Button variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
                取消
              </Button>
              <Button
                size="sm"
                disabled={!skillSource.trim()}
                onClick={submitSkill}
              >
                解析并预览
                <ArrowRight className="size-3.5" />
              </Button>
            </DialogFooter>
          </div>
        ) : (
          <div className="space-y-3">
            {unregisteredSkillDirs.length > 0 ? (
              <div className="space-y-1.5">
                <Label className="text-xs">检测到未登记的技能目录</Label>
                <div className="flex flex-wrap gap-1.5">
                  {unregisteredSkillDirs.map((dir) => (
                    <Button
                      key={dir}
                      size="xs"
                      variant="outline"
                      disabled={registering}
                      onClick={() => void submitWorkspacePath(dir)}
                    >
                      <FolderPlus className="size-3" />
                      {dir}
                    </Button>
                  ))}
                </div>
              </div>
            ) : null}

            <div className="space-y-1.5">
              <Label className="text-xs">工作区相对路径</Label>
              <Input
                value={workspaceDir}
                onChange={(e) => setWorkspaceDir(e.target.value)}
                placeholder=".claude/skills/my-skill"
                className="font-mono text-xs"
              />
              <p className="text-[11px] text-muted-foreground">
                指向本空间工作区内包含 `SKILL.md` 的目录路径。
              </p>
            </div>

            <DialogFooter>
              <Button variant="ghost" size="sm" onClick={() => onOpenChange(false)}>
                取消
              </Button>
              <Button
                size="sm"
                disabled={!workspaceDir.trim() || registering}
                onClick={() => void submitWorkspacePath(workspaceDir)}
              >
                {registering ? <Loader2 className="size-3.5 animate-spin" /> : null}
                登记目录
              </Button>
            </DialogFooter>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

export function PluginsSettingsDialog({
  open,
  onOpenChange,
  onSynced,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSynced: () => void;
}) {
  const [repos, setRepos] = useState<SkillRepoSummary[]>([]);
  const [token, setToken] = useState<SkillTokenInfo | null>(null);
  const [tokenScope, setTokenScope] = useState<SkillTokenScope>("tenant");
  const [tokenDraft, setTokenDraft] = useState("");
  const [mcpSourceRepo, setMcpSourceRepo] = useState("");
  const [busyKey, setBusyKey] = useState<string | null>(null);

  const load = useCallback(async () => {
    if (!open) return;
    void listSkillRepos()
      .then(setRepos)
      .catch(() => setRepos([]));
    void listSkillTokens()
      .then((res) => {
        const preferredScope: SkillTokenScope = res.canManagePlatform
          ? "platform"
          : "tenant";
        setTokenScope(preferredScope);
        const found =
          res.tokens.find((t) => t.scope === preferredScope) ??
          res.tokens[0] ??
          null;
        setToken(found);
      })
      .catch(() => {
        /* ignore if unauthorized */
      });
  }, [open]);

  useEffect(() => {
    void load();
  }, [load]);

  async function handleCheckSkillUpdates() {
    setBusyKey("skill-updates");
    try {
      const res = await checkSkillUpdates();
      const updatedCount = res.result.updated?.length ?? 0;
      toast.success(
        updatedCount > 0
          ? `已自动更新 ${updatedCount} 个技能`
          : "所有已安装技能均为最新版本",
      );
      onSynced();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyKey(null);
    }
  }

  async function handleSyncRepo(slug: string) {
    setBusyKey(`repo:${slug}`);
    try {
      await syncSkillRepo(slug);
      toast.success(`已同步 ${slug}`);
      await load();
      onSynced();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyKey(null);
    }
  }

  async function handleSaveToken() {
    if (!tokenDraft.trim()) return;
    setBusyKey("save-token");
    try {
      await saveSkillToken({
        provider: "github",
        token: tokenDraft.trim(),
        scope: tokenScope,
      });
      setTokenDraft("");
      toast.success("已保存 GitHub 访问令牌");
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyKey(null);
    }
  }

  async function handleRemoveToken() {
    if (!token) return;
    setBusyKey("remove-token");
    try {
      await deleteSkillToken("github", token.scope);
      toast.success("已移除 GitHub 访问令牌");
      setToken(null);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyKey(null);
    }
  }

  async function handleSyncMcpRegistries() {
    setBusyKey("mcp-sync");
    try {
      await api("/api/mcp/store/sync", {
        method: "POST",
        json: { force: true, maxPages: 25 },
      });
      toast.success("MCP 社区注册表已同步");
      onSynced();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyKey(null);
    }
  }

  async function handleAddMcpSource() {
    if (!mcpSourceRepo.trim()) return;
    setBusyKey("mcp-add-source");
    try {
      const res = await api<{ source: { name: string } }>(
        "/api/mcp/store/sources",
        {
          method: "POST",
          json: { repository: mcpSourceRepo.trim() },
        },
      );
      toast.success(`已添加 MCP 注册表源 ${res.source.name}`);
      setMcpSourceRepo("");
      onSynced();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusyKey(null);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>插件市场与源设置</DialogTitle>
          <DialogDescription className="text-xs">
            管理技能仓库缓存、GitHub 访问令牌以及 MCP 社区注册表。
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-5">
          <section className="space-y-2.5">
            <div className="flex items-center justify-between">
              <h3 className="text-xs font-medium text-muted-foreground">
                技能仓库与自动更新
              </h3>
              <Button
                size="xs"
                variant="outline"
                disabled={busyKey !== null}
                onClick={() => void handleCheckSkillUpdates()}
              >
                {busyKey === "skill-updates" ? (
                  <Loader2 className="size-3 animate-spin" />
                ) : (
                  <RefreshCw className="size-3" />
                )}
                检查技能更新
              </Button>
            </div>

            {repos.length > 0 ? (
              <div className="max-h-40 space-y-1 overflow-y-auto rounded-xl bg-surface-2/70 p-2 dark:bg-surface-3/60">
                {repos.map((r) => (
                  <div
                    key={r.repoKey}
                    className="flex items-center justify-between gap-2 rounded-lg px-2 py-1 text-xs"
                  >
                    <div className="min-w-0">
                      <span className="font-medium text-foreground">{r.name}</span>
                      <span className="ml-1.5 text-muted-foreground">
                        {r.pending
                          ? "待同步"
                          : `${r.skillCount} 项 · ${formatRelative(r.checkedAt)}`}
                      </span>
                    </div>
                    <Button
                      size="xs"
                      variant="ghost"
                      disabled={busyKey !== null}
                      onClick={() => void handleSyncRepo(r.slug)}
                    >
                      {busyKey === `repo:${r.slug}` ? (
                        <Loader2 className="size-3 animate-spin" />
                      ) : (
                        <RefreshCw className="size-3" />
                      )}
                      同步
                    </Button>
                  </div>
                ))}
              </div>
            ) : null}

            <div className="space-y-1.5 rounded-xl bg-surface-2/70 p-3 dark:bg-surface-3/60">
              <div className="flex items-center justify-between text-xs">
                <span className="font-medium">GitHub 访问令牌（提升拉取限额）</span>
                {token ? (
                  <span className="inline-flex items-center gap-1.5 font-mono text-muted-foreground">
                    ••••{token.hint}
                    <button
                      type="button"
                      onClick={() => void handleRemoveToken()}
                      className="text-muted-foreground hover:text-destructive"
                      title="移除令牌"
                    >
                      <Trash2 className="size-3.5" />
                    </button>
                  </span>
                ) : (
                  <span className="text-muted-foreground">未配置</span>
                )}
              </div>
              <div className="flex gap-2">
                <Input
                  type="password"
                  value={tokenDraft}
                  onChange={(e) => setTokenDraft(e.target.value)}
                  placeholder="ghp_… 或 github_pat_…"
                  className="font-mono text-xs"
                />
                <Button
                  size="sm"
                  variant="outline"
                  disabled={!tokenDraft.trim() || busyKey !== null}
                  onClick={() => void handleSaveToken()}
                >
                  {token ? "替换" : "保存"}
                </Button>
              </div>
            </div>
          </section>

          <section className="space-y-2.5 border-t border-border/60 pt-4">
            <div className="flex items-center justify-between">
              <h3 className="text-xs font-medium text-muted-foreground">
                MCP 社区注册表
              </h3>
              <Button
                size="xs"
                variant="outline"
                disabled={busyKey !== null}
                onClick={() => void handleSyncMcpRegistries()}
              >
                {busyKey === "mcp-sync" ? (
                  <Loader2 className="size-3 animate-spin" />
                ) : (
                  <RefreshCw className="size-3" />
                )}
                同步全部源
              </Button>
            </div>

            <div className="flex gap-2">
              <Input
                value={mcpSourceRepo}
                onChange={(e) => setMcpSourceRepo(e.target.value)}
                placeholder="添加自定义源仓库（owner/repo 或 marketplace.json URL）"
                className="font-mono text-xs"
              />
              <Button
                size="sm"
                variant="outline"
                disabled={!mcpSourceRepo.trim() || busyKey !== null}
                onClick={() => void handleAddMcpSource()}
              >
                <Plus className="size-3.5" />
                添加源
              </Button>
            </div>
          </section>
        </div>

        <DialogFooter>
          <Button size="sm" variant="ghost" onClick={() => onOpenChange(false)}>
            完成
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
