"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { type FormEvent, useCallback, useEffect, useId, useState } from "react";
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
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Field, FieldLabel } from "@/components/ui/field";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Tabs, TabsItem, TabsPanel } from "@/components/ui/tabs";
import { AdvancedFields } from "@/components/admin/advanced-fields";
import { ListGroup, ListRow, SettingsLoadError, SettingsRow } from "@/components/settings-shell";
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
  // 正在登记的来源："input" 是手填目录，其余是列表里的目录。
  const [registering, setRegistering] = useState<string | null>(null);
  const idPrefix = useId();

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

  async function submitWorkspacePath(targetPath: string, source = "input") {
    if (scope.kind !== "space" || !targetPath.trim()) return;
    setRegistering(source);
    try {
      await registerSpaceSkill(scope.spaceId, targetPath.trim());
      toast.success(`已登记工作区技能目录 ${targetPath.trim()}`);
      setWorkspaceDir("");
      onRegisteredWorkspaceSkill();
      onOpenChange(false);
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setRegistering(null);
    }
  }

  const mcpIncomplete = mcpMode === "http" ? !httpUrl.trim() : mcpMode === "stdio" ? !stdioPkg.trim() : !jsonSnippet.trim();
  const showMcpChoices = mcpMode === "json" && choices.length > 0;
  const tabIndex = Math.max(0, tabs.findIndex((item) => item.id === tab));

  function handleSubmit(event: FormEvent) {
    event.preventDefault();
    if (tab === "mcp") {
      if (!mcpIncomplete && !showMcpChoices) submitMcp();
    } else if (tab === "skill") {
      submitSkill();
    } else if (registering === null) {
      void submitWorkspacePath(workspaceDir);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg" className="max-h-[90dvh] overflow-y-auto">
        <form onSubmit={handleSubmit} className="flex min-w-0 flex-col wrap-anywhere">
          <DialogHeader className="pr-8">
            <DialogTitle>添加插件</DialogTitle>
            <DialogDescription>{scopeLabel}</DialogDescription>
          </DialogHeader>
          <div className="flex min-w-0 flex-col gap-4">
            <Tabs
              aria-label="插件类型"
              idPrefix={idPrefix}
              selectedIndex={tabIndex}
              onSelect={(index) => setTab(tabs[index]?.id ?? "mcp")}
            >
              {tabs.map((item, index) => (
                <TabsItem key={item.id} index={index} label={item.label} />
              ))}
            </Tabs>
            <TabsPanel index={tabIndex} selectedIndex={tabIndex} idPrefix={idPrefix} className="flex min-w-0 flex-col gap-4">
              {tab === "mcp" ? (
                <>
                  <Field>
                    <FieldLabel htmlFor={`${idPrefix}-mcp-mode`}>添加方式</FieldLabel>
                    <Select value={mcpMode} onValueChange={(value) => setMcpMode(value as McpCustomMode)}>
                      <SelectTrigger id={`${idPrefix}-mcp-mode`} placeholder="选择添加方式" />
                      <SelectContent>
                        {mcpModes.map((item, index) => (
                          <SelectItem key={item.id} index={index} value={item.id}>{item.label}</SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </Field>
                  {mcpMode === "http" ? (
                    <>
                      <Field>
                        <FieldLabel htmlFor={`${idPrefix}-http-url`}>服务地址</FieldLabel>
                        <Input id={`${idPrefix}-http-url`} value={httpUrl} autoComplete="off" type={safeConnectionText(httpUrl) !== httpUrl ? "password" : "text"}
                          onChange={(e) => setHttpUrl(e.target.value)} placeholder="https://mcp.example.com/mcp" />
                      </Field>
                      <AdvancedFields>
                        <Field>
                          <FieldLabel htmlFor={`${idPrefix}-http-name`}>名称</FieldLabel>
                          <Input id={`${idPrefix}-http-name`} value={httpName} onChange={(e) => setHttpName(e.target.value)} placeholder="默认使用域名" />
                        </Field>
                      </AdvancedFields>
                    </>
                  ) : mcpMode === "stdio" ? (
                    <>
                      <div className="grid min-w-0 gap-4 sm:grid-cols-[9rem_minmax(0,1fr)]">
                        <Field>
                          <FieldLabel htmlFor={`${idPrefix}-stdio-mgr`}>运行器</FieldLabel>
                          <Select value={stdioMgr} onValueChange={(value) => setStdioMgr(value === "npm" ? "npm" : "pypi")}>
                            <SelectTrigger id={`${idPrefix}-stdio-mgr`} placeholder="选择运行器" />
                            <SelectContent>
                              {PKG_ITEMS.map((pkg, index) => (
                                <SelectItem key={pkg.value} index={index} value={pkg.value}>{pkg.label}</SelectItem>
                              ))}
                            </SelectContent>
                          </Select>
                        </Field>
                        <Field className="min-w-0">
                          <FieldLabel htmlFor={`${idPrefix}-stdio-pkg`}>包名</FieldLabel>
                          <Input id={`${idPrefix}-stdio-pkg`} value={stdioPkg} onChange={(e) => setStdioPkg(e.target.value)}
                            placeholder={stdioMgr === "npm" ? "@modelcontextprotocol/server-filesystem" : "markitdown-mcp"} />
                        </Field>
                      </div>
                      <AdvancedFields>
                        <Field>
                          <FieldLabel htmlFor={`${idPrefix}-stdio-args`}>附加参数</FieldLabel>
                          <Input id={`${idPrefix}-stdio-args`} type={safeConnectionText(stdioArgs) !== stdioArgs ? "password" : "text"} autoComplete="off" value={stdioArgs} onChange={(e) => setStdioArgs(e.target.value)} placeholder="/data" />
                        </Field>
                        <Field>
                          <FieldLabel htmlFor={`${idPrefix}-stdio-name`}>名称</FieldLabel>
                          <Input id={`${idPrefix}-stdio-name`} value={stdioName} onChange={(e) => setStdioName(e.target.value)} placeholder="默认使用包名" />
                        </Field>
                      </AdvancedFields>
                    </>
                  ) : (
                    <>
                      {privateSnippet ? (
                        <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
                          <span role="status" className="text-body text-muted-foreground">已粘贴配置，敏感内容已隐藏</span>
                          <Button type="button" variant="secondary" size="compact" onClick={() => { setChoices([]); setJsonSnippet(""); }}>重新填写</Button>
                        </div>
                      ) : (
                        <Field>
                          <FieldLabel htmlFor={`${idPrefix}-json`}>mcpServers JSON{allowStdioMcp ? "" : "（仅远程服务）"}</FieldLabel>
                          <Textarea id={`${idPrefix}-json`} rows={6} className={safeConnectionText(jsonSnippet) !== jsonSnippet ? "[-webkit-text-security:disc]" : undefined} spellCheck={false} autoComplete="off" value={jsonSnippet}
                            onChange={(e) => { setChoices([]); setJsonSnippet(e.target.value); }} />
                        </Field>
                      )}
                      {showMcpChoices ? (
                        <section className="flex min-w-0 flex-col gap-2">
                          <h3 className="text-body font-medium">选择要安装的服务</h3>
                          <ListGroup aria-label="选择要安装的服务">
                            {choices.map((choice, index) => (
                              <ListRow key={index} title={choice.name} onClick={() => openConfig(choice)} />
                            ))}
                          </ListGroup>
                        </section>
                      ) : null}
                    </>
                  )}
                </>
              ) : tab === "skill" ? (
                <Field>
                  <FieldLabel htmlFor={`${idPrefix}-skill`}>安装命令、GitHub 仓库或技能链接</FieldLabel>
                  <Textarea id={`${idPrefix}-skill`} rows={3} className={safeConnectionText(skillSource) !== skillSource ? "[-webkit-text-security:disc]" : undefined} value={skillSource} onChange={(e) => setSkillSource(e.target.value)}
                    placeholder="owner/repo"
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
                        e.preventDefault();
                        submitSkill();
                      }
                    }} />
                </Field>
              ) : (
                <>
                  {unregisteredSkillDirs.length ? (
                    <section className="flex min-w-0 flex-col gap-2">
                      <h3 className="text-body font-medium">未登记的技能目录</h3>
                      <ListGroup aria-label="未登记的技能目录">
                        {unregisteredSkillDirs.map((dir) => (
                          <ListRow
                            key={dir}
                            title={dir}
                            actions={
                              <Button type="button" variant="secondary" size="compact" aria-label={`登记 ${dir}`}
                                loading={registering === `dir:${dir}`} disabled={registering !== null}
                                onClick={() => void submitWorkspacePath(dir, `dir:${dir}`)}>
                                登记
                              </Button>
                            }
                          />
                        ))}
                      </ListGroup>
                    </section>
                  ) : null}
                  <Field>
                    <FieldLabel htmlFor={`${idPrefix}-workspace-dir`}>包含 SKILL.md 的目录（相对路径）</FieldLabel>
                    <Input id={`${idPrefix}-workspace-dir`} value={workspaceDir} onChange={(e) => setWorkspaceDir(e.target.value)} placeholder=".claude/skills/my-skill" />
                  </Field>
                </>
              )}
            </TabsPanel>
          </div>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>取消</Button>
            {tab === "mcp" ? (
              showMcpChoices ? null : <Button type="submit" disabled={mcpIncomplete}>下一步</Button>
            ) : tab === "skill" ? (
              <Button type="submit" disabled={!skillSource.trim()}>预览</Button>
            ) : (
              <Button type="submit" loading={registering === "input"} disabled={!workspaceDir.trim() || registering !== null}>
                登记目录
              </Button>
            )}
          </DialogFooter>
        </form>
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

  const scopeName = tokenScope === "platform" ? "平台" : "团队";

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="lg" className="max-h-[90dvh] overflow-y-auto">
        <DialogHeader className="pr-8">
          <DialogTitle>插件设置</DialogTitle>
          <DialogDescription>管理技能仓库和 MCP 来源。</DialogDescription>
        </DialogHeader>
        <div className="flex min-w-0 flex-col gap-6 wrap-anywhere">
          <section className="flex min-w-0 flex-col gap-1">
            <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
              <h3 className="text-subtitle font-medium">技能仓库</h3>
              <Button variant="secondary" size="compact" loading={busyKey === "skill-updates"} disabled={busyKey !== null}
                onClick={() => void handleCheckSkillUpdates()}>
                更新全部技能
              </Button>
            </div>
            <div className="flex min-w-0 flex-col divide-y divide-border">
              {repoError ? (
                <div className="py-3">
                  <SettingsLoadError label="技能仓库" error="仓库加载失败" onRetry={() => void load()} />
                </div>
              ) : repos.map((repo) => (
                <SettingsRow key={repo.repoKey} label={repo.name} description={repo.pending ? "待同步" : undefined}>
                  <Button variant="secondary" size="compact" aria-label={`同步 ${repo.name}`}
                    loading={busyKey === `repo:${repo.slug}`} disabled={busyKey !== null}
                    onClick={() => void handleSyncRepo(repo.slug)}>
                    同步
                  </Button>
                </SettingsRow>
              ))}
              {tokenStatus === "failed" ? (
                <div className="py-3">
                  <SettingsLoadError label="GitHub 令牌设置" error="无法读取 GitHub 令牌设置" onRetry={() => void load()} />
                </div>
              ) : tokenStatus === "ready" ? (
                <SettingsRow
                  stacked
                  label={`GitHub 令牌（${scopeName}）`}
                  description="用于同步私有仓库。"
                  htmlFor="plugin-github-token"
                >
                  <Input id="plugin-github-token" size="compact" className="min-w-0 flex-1 basis-48" type="password" autoComplete="off" value={tokenDraft}
                    onChange={(e) => setTokenDraft(e.target.value)} placeholder={token ? "已保存" : "输入访问令牌"} />
                  <Button variant="secondary" size="compact" loading={busyKey === "save-token"}
                    disabled={!tokenDraft.trim() || busyKey !== null} onClick={() => void handleSaveToken()}>
                    {token ? "替换" : "保存"}
                  </Button>
                  {token ? (
                    <Button variant="destructive" size="compact" loading={busyKey === "remove-token"}
                      disabled={busyKey !== null} onClick={() => void handleRemoveToken()}>
                      移除令牌
                    </Button>
                  ) : null}
                </SettingsRow>
              ) : null}
            </div>
          </section>
          <section className="flex min-w-0 flex-col gap-1">
            <div className="flex min-w-0 flex-wrap items-center justify-between gap-2">
              <h3 className="text-subtitle font-medium">MCP 来源</h3>
              <Button variant="secondary" size="compact" loading={busyKey === "mcp-sync"} disabled={busyKey !== null}
                onClick={() => void handleSyncMcpRegistries()}>
                全部同步
              </Button>
            </div>
            <SettingsRow stacked label="添加来源" description="仓库名或 marketplace.json 地址。" htmlFor="plugin-mcp-source">
              <Input id="plugin-mcp-source" size="compact" className="min-w-0 flex-1 basis-48" type={safeConnectionText(mcpSourceRepo) !== mcpSourceRepo ? "password" : "text"} autoComplete="off" value={mcpSourceRepo} placeholder="owner/repo"
                onChange={(e) => setMcpSourceRepo(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && mcpSourceRepo.trim() && busyKey === null) {
                    e.preventDefault();
                    void handleAddMcpSource();
                  }
                }} />
              <Button variant="secondary" size="compact" loading={busyKey === "mcp-add-source"}
                disabled={!mcpSourceRepo.trim() || busyKey !== null} onClick={() => void handleAddMcpSource()}>
                添加
              </Button>
            </SettingsRow>
          </section>
        </div>
        <DialogFooter>
          <Button variant="secondary" onClick={() => onOpenChange(false)}>关闭</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
