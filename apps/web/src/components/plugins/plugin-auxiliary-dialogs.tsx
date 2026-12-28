"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { api, ApiError } from "@/lib/api";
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
  listSkillRepos,
  listSkillTokens,
  registerSpaceSkill,
  saveSkillToken,
  syncSkillRepo,
  type SkillRepoSummary,
  type SkillTokenInfo,
  type SkillTokenScope,
} from "@/lib/skills";
import { cn } from "@/lib/utils";

type AddTab = "mcp" | "skill" | "workspace";
type McpCustomMode = "http" | "stdio" | "json";

const PKG_ITEMS = [
  { value: "npm", label: "npm (npx)" },
  { value: "pypi", label: "PyPI (uvx)" },
];

// Keep a completed private paste out of the DOM, including when the dialog reopens.
function containsPrivateConfig(raw: string) {
  if (!raw.trimEnd().endsWith("}")) return false;
  try {
    JSON.parse(raw);
    return /"(?:headers|env)"\s*:/i.test(raw) || safeConnectionText(raw) !== raw;
  } catch {
    return false;
  }
}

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
  const [tab, setTab] = useState<AddTab>(defaultTab);
  const [mcpMode, setMcpMode] = useState<McpCustomMode>("http");

  const [httpUrl, setHttpUrl] = useState("");
  const [httpName, setHttpName] = useState("");

  const [stdioMgr, setStdioMgr] = useState<"npm" | "pypi">("npm");
  const [stdioPkg, setStdioPkg] = useState("");
  const [stdioArgs, setStdioArgs] = useState("");
  const [stdioName, setStdioName] = useState("");

  const [jsonSnippet, setJsonSnippet] = useState("");
  const [choices, setChoices] = useState<UnifiedMcpConfig[]>([]);
  const privateSnippet = containsPrivateConfig(jsonSnippet);
  const [skillSource, setSkillSource] = useState("");

  const [workspaceDir, setWorkspaceDir] = useState("");
  const [registering, setRegistering] = useState(false);

  const allowStdioMcp = scope.kind !== "tenant";
  const allowWorkspaceDir = scope.kind === "space";

  useEffect(() => {
    if (!open) return;
    setChoices([]);
    if (defaultTab === "workspace" && !allowWorkspaceDir) {
      setTab("mcp");
    } else {
      setTab(defaultTab);
    }
  }, [open, defaultTab, allowWorkspaceDir]);

  useEffect(() => {
    if (!allowWorkspaceDir && tab === "workspace") {
      setTab("mcp");
    }
    if (!allowStdioMcp && mcpMode === "stdio") {
      setMcpMode("http");
    }
  }, [allowWorkspaceDir, allowStdioMcp, tab, mcpMode]);

  const tabs: Array<{ id: AddTab; label: string }> = [
    { id: "mcp", label: "MCP" },
    { id: "skill", label: "技能" },
    ...(allowWorkspaceDir ? ([{ id: "workspace", label: "工作区目录" }] as const) : []),
  ];
  const mcpModes: Array<{ id: McpCustomMode; label: string }> = [
    { id: "http", label: "远程地址" },
    ...(allowStdioMcp ? ([{ id: "stdio", label: "本地包" }] as const) : []),
    { id: "json", label: "JSON" },
  ];

  function openConfig(config: UnifiedMcpConfig) {
    setChoices([]);
    onOpenChange(false);
    onStartMcpInstall(config);
  }

  function submitMcp() {
    if (mcpMode === "http") {
      if (!httpUrl.trim()) {
        toast.error("请填写远程 MCP 地址");
        return;
      }
      openConfig(fromHttpUrl({ mcpUrl: httpUrl.trim(), name: httpName.trim() || undefined }));
      return;
    }

    if (mcpMode === "stdio") {
      if (!allowStdioMcp) {
        toast.error("请切换到空间或 Agent 安装本地服务。");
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
      openConfig(cfg);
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
          "团队仅支持远程服务，请切换到空间或 Agent 安装本地服务。",
        );
        return;
      }
      if (allowedConfigs.length > 1) {
        setChoices(allowedConfigs);
        return;
      }
      openConfig(allowedConfigs[0]!);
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
      toast.error(safeConnectionText(err));
    } finally {
      setRegistering(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="min-w-0 grid-cols-1 overflow-y-auto p-4 sm:max-w-lg sm:p-6 [overflow-wrap:anywhere]">
        <DialogHeader className="gap-1 pr-8">
          <DialogTitle className="text-xl leading-tight font-normal">添加插件</DialogTitle>
          <DialogDescription>{scopeLabel}</DialogDescription>
        </DialogHeader>
        <div className="flex flex-wrap gap-1 rounded-xl bg-muted/60 p-1">
          {tabs.map((item) => (
            <button key={item.id} type="button" aria-pressed={tab === item.id} onClick={() => setTab(item.id)}
              className={cn("rounded-lg px-3 py-2 transition-colors ease-fluid active:bg-active focus-visible:ring-2 focus-visible:ring-ring", tab === item.id
                ? "bg-popover font-medium text-foreground shadow-surface-1"
                : "text-muted-foreground hover:bg-hover hover:text-foreground")}>
              {item.label}
            </button>
          ))}
        </div>
        {tab === "mcp" ? (
          <>
            <fieldset className="flex min-w-0 flex-wrap gap-x-4 gap-y-2">
              <legend className="sr-only">添加方式</legend>
              {mcpModes.map((item) => (
                <label key={item.id} className="flex min-h-8 items-center gap-2">
                  <input type="radio" name="mcp-add-method" value={item.id} className="size-4 accent-foreground"
                    checked={mcpMode === item.id} onChange={() => setMcpMode(item.id)} />
                  {item.label}
                </label>
              ))}
            </fieldset>
            {mcpMode === "http" ? (
              <>
                <label className="block space-y-1">服务地址
                  <Input value={httpUrl} autoComplete="off" type={safeConnectionText(httpUrl) !== httpUrl ? "password" : "text"}
                    onChange={(e) => setHttpUrl(e.target.value)} placeholder="https://mcp.example.com/mcp" />
                </label>
                <label className="block space-y-1">名称（选填）
                  <Input value={httpName} onChange={(e) => setHttpName(e.target.value)} placeholder="默认使用域名" />
                </label>
              </>
            ) : mcpMode === "stdio" ? (
              <>
                <div className="grid gap-3 sm:grid-cols-[8rem_minmax(0,1fr)]">
                  <label className="flex flex-col gap-1">运行器
                    <select value={stdioMgr} className="h-8 w-full rounded-lg border border-input bg-popover px-2 text-foreground"
                      onChange={(e) => setStdioMgr(e.target.value === "npm" ? "npm" : "pypi")}>
                      {PKG_ITEMS.map((pkg) => <option key={pkg.value} value={pkg.value}>{pkg.label}</option>)}
                    </select>
                  </label>
                  <label className="block min-w-0 space-y-1">包名
                    <Input value={stdioPkg} onChange={(e) => setStdioPkg(e.target.value)}
                      placeholder={stdioMgr === "npm" ? "@modelcontextprotocol/server-filesystem" : "markitdown-mcp"} />
                  </label>
                </div>
                <label className="block space-y-1">附加参数（选填）
                  <Input type={safeConnectionText(stdioArgs) !== stdioArgs ? "password" : "text"} autoComplete="off" value={stdioArgs} onChange={(e) => setStdioArgs(e.target.value)} placeholder="/data" />
                </label>
                <label className="block space-y-1">名称（选填）
                  <Input value={stdioName} onChange={(e) => setStdioName(e.target.value)} placeholder="默认使用包名" />
                </label>
              </>
            ) : (
              <>
                {privateSnippet ? (
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span role="status">已粘贴配置，敏感内容已隐藏</span>
                    <Button variant="outline" onClick={() => { setChoices([]); setJsonSnippet(""); }}>重新填写</Button>
                  </div>
                ) : (
                  <label className="block space-y-1">mcpServers JSON{allowStdioMcp ? "" : "（仅远程服务）"}
                    <Textarea rows={6} className={safeConnectionText(jsonSnippet) !== jsonSnippet ? "[-webkit-text-security:disc]" : undefined} spellCheck={false} autoComplete="off" value={jsonSnippet}
                      onChange={(e) => { setChoices([]); setJsonSnippet(e.target.value); }} />
                  </label>
                )}
                {choices.length ? (
                  <section>
                    <h3>选择要安装的服务</h3>
                    <ul className="mt-2 space-y-1">
                      {choices.map((choice, index) => (
                        <li key={index}>
                          <button type="button" className="w-full rounded-lg px-3 py-2.5 text-left transition-colors hover:bg-hover focus-visible:ring-2 focus-visible:ring-ring active:bg-active" onClick={() => openConfig(choice)}>
                            {choice.name}
                          </button>
                        </li>
                      ))}
                    </ul>
                  </section>
                ) : null}
              </>
            )}
            {mcpMode !== "json" || !choices.length ? (
              <DialogFooter>
                <Button onClick={submitMcp} disabled={mcpMode === "http" ? !httpUrl.trim() : mcpMode === "stdio" ? !stdioPkg.trim() : !jsonSnippet.trim()}>
                  下一步
                </Button>
              </DialogFooter>
            ) : null}
          </>
        ) : tab === "skill" ? (
          <>
            <label className="block space-y-1">安装命令、GitHub 仓库或技能链接
              <Textarea rows={3} className={safeConnectionText(skillSource) !== skillSource ? "[-webkit-text-security:disc]" : undefined} value={skillSource} onChange={(e) => setSkillSource(e.target.value)}
                placeholder="owner/repo"
                onKeyDown={(e) => {
                  if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                    e.preventDefault();
                    submitSkill();
                  }
                }} />
            </label>
            <DialogFooter>
              <Button disabled={!skillSource.trim()} onClick={submitSkill}>预览</Button>
            </DialogFooter>
          </>
        ) : (
          <>
            {unregisteredSkillDirs.length ? (
              <div className="space-y-2">
                <h3>未登记的技能目录</h3>
                <div className="flex flex-wrap gap-2">
                  {unregisteredSkillDirs.map((dir) => (
                    <Button key={dir} variant="outline" className="h-auto max-w-full py-2 whitespace-normal"
                      disabled={registering} aria-label={`登记 ${dir}`} onClick={() => void submitWorkspacePath(dir)}>{dir}</Button>
                  ))}
                </div>
              </div>
            ) : null}
            <label className="block space-y-1">包含 SKILL.md 的目录（相对路径）
              <Input value={workspaceDir} onChange={(e) => setWorkspaceDir(e.target.value)} placeholder=".claude/skills/my-skill" />
            </label>
            <DialogFooter>
              <Button disabled={!workspaceDir.trim() || registering} onClick={() => void submitWorkspacePath(workspaceDir)}>
                {registering ? "登记中…" : "登记目录"}
              </Button>
            </DialogFooter>
          </>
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
  const { confirm } = useConfirmDialog();
  const [repoError, setRepoError] = useState(false);
  const [tokenStatus, setTokenStatus] = useState<"loading" | "ready" | "denied" | "failed">("loading");
  const [repos, setRepos] = useState<SkillRepoSummary[]>([]);
  const [token, setToken] = useState<SkillTokenInfo | null>(null);
  const [tokenScope, setTokenScope] = useState<SkillTokenScope>("tenant");
  const [tokenDraft, setTokenDraft] = useState("");
  const [mcpSourceRepo, setMcpSourceRepo] = useState("");
  const [busyKey, setBusyKey] = useState<string | null>(null);

  const load = useCallback(async () => {
    if (!open) return;
    setRepoError(false);
    void listSkillRepos()
      .then(setRepos)
      .catch(() => setRepoError(true));
    void listSkillTokens()
      .then((res) => {
        const preferredScope: SkillTokenScope = res.canManagePlatform
          ? "platform"
          : "tenant";
        setTokenScope(preferredScope);
        const found =
          res.tokens.find((t) => t.scope === preferredScope && t.provider === "github") ??
          null;
        setToken(found);
        setTokenStatus("ready");
      })
      .catch((err) => {
        const denied = err instanceof ApiError && (err.status === 403 || err.status === 401);
        setTokenStatus(denied ? "denied" : "failed");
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
      toast.error(safeConnectionText(err));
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
      toast.error(safeConnectionText(err));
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
      toast.error(safeConnectionText(err, [tokenDraft]));
    } finally {
      setBusyKey(null);
    }
  }

  async function handleRemoveToken() {
    if (!token) return;
    const ok = await confirm({
      title: "移除 GitHub 访问令牌？",
      description: `移除后，${token.scope === "platform" ? "平台" : "团队"}将无法用此令牌同步私有仓库。`,
      confirmLabel: "移除",
      destructive: true,
    });
    if (!ok) return;
    setBusyKey("remove-token");
    try {
      await deleteSkillToken("github", token.scope);
      toast.success("已移除 GitHub 访问令牌");
      setToken(null);
      await load();
    } catch (err) {
      toast.error(safeConnectionText(err));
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
      toast.success("已同步 MCP 来源");
      onSynced();
    } catch (err) {
      toast.error(safeConnectionText(err));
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
      toast.success(`已添加 MCP 来源 ${res.source.name}`);
      setMcpSourceRepo("");
      onSynced();
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setBusyKey(null);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="min-w-0 grid-cols-1 gap-6 overflow-y-auto p-4 sm:max-w-xl sm:p-6 [overflow-wrap:anywhere]">
        <DialogHeader className="pr-8">
          <DialogTitle className="text-xl leading-tight font-normal">插件设置</DialogTitle>
        </DialogHeader>
        <Card size="sm" className="gap-3 bg-muted/50 px-4 shadow-none">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-base font-medium">技能仓库</h3>
            <Button variant="outline" disabled={busyKey !== null} onClick={() => void handleCheckSkillUpdates()}>
              {busyKey === "skill-updates" ? "更新中…" : "更新全部技能"}
            </Button>
          </div>
          {repoError ? (
            <div className="flex items-center gap-2" role="alert">
              仓库加载失败
              <Button variant="outline" onClick={() => void load()}>重试</Button>
            </div>
          ) : repos.length ? (
            <ul className="space-y-1">
              {repos.map((repo) => (
                <li key={repo.repoKey} className="flex items-center justify-between gap-3 py-2">
                  <div className="min-w-0">
                    {repo.name}
                    {repo.pending ? <p className="text-muted-foreground">待同步</p> : null}
                  </div>
                  <Button variant="ghost" disabled={busyKey !== null} aria-label={`同步 ${repo.name}`}
                    onClick={() => void handleSyncRepo(repo.slug)}>
                    {busyKey === `repo:${repo.slug}` ? "同步中…" : "同步"}
                  </Button>
                </li>
              ))}
            </ul>
          ) : null}
          {tokenStatus === "failed" ? (
            <div className="flex flex-wrap items-center gap-2" role="alert">
              无法读取 GitHub 令牌设置
              <Button variant="outline" onClick={() => void load()}>重试</Button>
            </div>
          ) : tokenStatus === "ready" ? (
            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <label htmlFor="plugin-github-token">GitHub 令牌（{tokenScope === "platform" ? "平台" : "团队"}）</label>
                {token ? (
                  <Button variant="ghost" className="text-destructive" disabled={busyKey !== null} onClick={() => void handleRemoveToken()}>
                    {busyKey === "remove-token" ? "移除中…" : "移除令牌"}
                  </Button>
                ) : null}
              </div>
              <div className="flex gap-2">
                <Input id="plugin-github-token" type="password" autoComplete="off" value={tokenDraft}
                  onChange={(e) => setTokenDraft(e.target.value)} placeholder={token ? "已保存" : "输入访问令牌"} />
                <Button variant="outline" disabled={!tokenDraft.trim() || busyKey !== null} onClick={() => void handleSaveToken()}>
                  {busyKey === "save-token" ? "保存中…" : token ? "替换" : "保存"}
                </Button>
              </div>
            </div>
          ) : null}
        </Card>
        <Card size="sm" className="gap-3 bg-muted/50 px-4 shadow-none">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-base font-medium">MCP 来源</h3>
            <Button variant="outline" disabled={busyKey !== null} onClick={() => void handleSyncMcpRegistries()}>
              {busyKey === "mcp-sync" ? "同步中…" : "全部同步"}
            </Button>
          </div>
          <div className="space-y-2">
            <label htmlFor="plugin-mcp-source">仓库名或 marketplace.json 地址</label>
            <div className="flex gap-2">
              <Input id="plugin-mcp-source" type={safeConnectionText(mcpSourceRepo) !== mcpSourceRepo ? "password" : "text"} autoComplete="off" value={mcpSourceRepo} placeholder="owner/repo" onChange={(e) => setMcpSourceRepo(e.target.value)} />
              <Button variant="outline" disabled={!mcpSourceRepo.trim() || busyKey !== null} onClick={() => void handleAddMcpSource()}>
                {busyKey === "mcp-add-source" ? "添加中…" : "添加"}
              </Button>
            </div>
          </div>
        </Card>
      </DialogContent>
    </Dialog>
  );
}
