"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { SpaceSettingsSection } from "@/components/space-settings-section";
import { RuntimeIcon } from "@/components/chat/runtime-icon";

import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { ArrowLeft, ChevronRight, Download, Loader2, Plus, RefreshCw, Terminal, Trash2, Users } from "lucide-react";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  SettingsRow,
  SettingsSaveIndicator,
} from "@/components/settings-shell";
import { useAutoSave } from "@/hooks/use-auto-save";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { PageLoading, ProgressLinear } from "@/components/ui/progress-linear";
import { cn } from "@/lib/utils";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  fetchAcpConfig,
  addAcpInstance,
  saveAcpConfig,
  fetchAcpDeviceLogin,
  startAcpDeviceLogin,
  pollAcpDeviceLogin,
  cancelAcpDeviceLogin,
  fetchAcpAuthRecovery,
  acknowledgeAcpAuthRecovery,
  type AcpAuthRecovery,
  installAcpAdapter,
  fetchAcpAdapterInstalls,
  fetchAcpAdapterStatus,
  type AcpAdapterInstallProgress,
  type AcpSettingsTarget,
  type AcpAdapterStatus,
  type AcpDeviceAttempt,
} from "@/lib/acp";
import { classifyAcpAuthError, describeAcpAuthError, describeAcpDeviceAttemptError } from "@/lib/acp-auth-errors";
import { expiredLogin, loginFailure, loginNeedsAccountCheck, loginPollDelay } from "@/lib/acp-login";
import { codexVerificationUrl, loginCodexOnNode } from "@/lib/codex-node-login";
import { WorkspaceTerminalDialog } from "@/components/workspace-terminal-dialog";
import { useTerminalLoginWindow } from "@/hooks/use-terminal-login-window";
import type { AcpAgentConfig, AcpAgentSetup, AcpManagedField, AcpPublicProfile, AcpSetupMode } from "@zakura/shared";
import {
  acpManualSetupCommand,
  acpAdapterId,
  acpAgentByProfile,
  lookupBuiltinAcpProfile,
  isMaskedAcpSecret,
  missingRequiredAcpField,
  parseAcpAgentSetup,
  publicProfileForSetup,
  supportsAcpZakuraRoute,
  ZAKURA_RUNTIME_ID,
} from "@zakura/shared";

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const value = bytes / 1024 ** index;
  return `${value >= 100 || index === 0 ? value.toFixed(0) : value.toFixed(1)} ${units[index]}`;
}

export function SpaceAcpPanel({ spaceId }: { spaceId: string }) {
  const id = spaceId;
  const { confirm } = useConfirmDialog();
  const [config, setConfig] = useState<AcpAgentConfig | null>(null);
  const [profiles, setProfiles] = useState<AcpPublicProfile[]>([]);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [configError, setConfigError] = useState<string | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [adding, setAdding] = useState(false);
  const [search, setSearch] = useState("");
  const [creating, setCreating] = useState(false);
  const [adapterId, setAdapterId] = useState<string | null>(null);
  const [accountsOpen, setAccountsOpen] = useState(false);
  const [guideId, setGuideId] = useState<string | null>(null);
  const [customId, setCustomId] = useState("");
  const [customDialogOpen, setCustomDialogOpen] = useState(false);
  const [terminalOpen, setTerminalOpen] = useState(false);
  const loginWindow = useTerminalLoginWindow(terminalOpen);
  const [terminalProfile, setTerminalProfile] = useState<string>();
  const [terminalProfileId, setTerminalProfileId] = useState<string>();
  const configRef = useRef<AcpAgentConfig | null>(null);
  const [adapterStatuses, setAdapterStatuses] = useState<AcpAdapterStatus[]>([]);
  const [installJobs, setInstallJobs] = useState<Record<string, AcpAdapterInstallProgress>>({});
  const requestedInstallsRef = useRef(new Set<string>());
  const notifiedInstallsRef = useRef(new Set<string>());
  const [installOutput, setInstallOutput] = useState<string | null>(null);
  const [checkingUpdates, setCheckingUpdates] = useState(false);
  const [authRecoveryVersion, setAuthRecoveryVersion] = useState(0);

  const persist = useCallback(
    async (patch: Partial<AcpAgentConfig>) => {
      const current = configRef.current;
      if (!current) return;
      const next: AcpAgentConfig = {
        permissionPolicy: patch.permissionPolicy ?? current.permissionPolicy,
        permissionGrants: patch.permissionGrants ?? current.permissionGrants,
        defaultRuntime: patch.defaultRuntime ?? current.defaultRuntime,
        agents: patch.agents ?? current.agents,
      };
      const res = await saveAcpConfig({ spaceId: id }, next);
      // 保存响应里的敏感字段是掩码；直接回填会把正在输入框里编辑的内容
      // 覆盖成 ***xxxx。本地仍在编辑（非掩码）时保留本地值。
      const merged = preserveEditingSecrets(configRef.current ?? next, res.config);
      // A completed save must not replace input edited while it was in flight.
      if (configRef.current === current) {
        configRef.current = merged;
        setConfig(merged);
      }
      setProfiles(res.profiles);
      setConfigError(res.configError ?? null);
    },
    [id],
  );

  const { status, error, schedule, saveNow } = useAutoSave(persist);

  const load = useCallback(async () => {
    setLoadError(null);
    try {
      const [res, adapters, installs] = await Promise.all([
        fetchAcpConfig({ spaceId: id }),
        fetchAcpAdapterStatus({ spaceId: id }).catch(() => []),
        fetchAcpAdapterInstalls({ spaceId: id }).catch(() => []),
      ]);
      configRef.current = res.config;
      setConfig(res.config);
      setProfiles(Array.isArray(res.profiles) ? res.profiles : []);
      setConfigError(res.configError ?? null);
      setAdapterStatuses(Array.isArray(adapters) ? adapters : []);
      const safeInstalls = Array.isArray(installs) ? installs : [];
      setInstallJobs(Object.fromEntries(safeInstalls.map((job) => [job.profileId, job])));
    } catch (err) {
      const message = err instanceof Error ? err.message : String(err);
      setLoadError(message);
      toast.error(safeConnectionText(message));
    }
  }, [id]);

  useEffect(() => {
    void load();
  }, [load]);

  const hasActiveInstall = Object.values(installJobs).some(
    (job) => job.state === "queued" || job.state === "pulling",
  );

  useEffect(() => {
    if (!hasActiveInstall) return;
    let stopped = false;
    let inFlight = false;
    const poll = async () => {
      if (inFlight) return;
      inFlight = true;
      try {
        const installs = await fetchAcpAdapterInstalls({ spaceId: id });
        if (!stopped && Array.isArray(installs)) {
          setInstallJobs((current) => {
            const next = Object.fromEntries(installs.map((job) => [job.profileId, job]));
            // Keep the immediate local feedback until the POST that creates the
            // server-side job returns. Otherwise this poll can win the race and
            // make a rebuild click look like it did nothing.
            for (const [profileId, job] of Object.entries(current)) {
              const incoming = next[profileId];
              if (job.message.startsWith("正在提交") || !incoming ||
                  Date.parse(incoming.startedAt) < Date.parse(job.startedAt) ||
                  (incoming.startedAt === job.startedAt && (job.state === "completed" || job.state === "failed"))) {
                next[profileId] = job;
              }
            }
            return next;
          });
        }
      } catch {
        // A transient poll failure must not turn a healthy background pull into
        // a user-visible install failure. The next tick will retry.
      } finally {
        inFlight = false;
      }
    };
    const timer = window.setInterval(() => void poll(), 600);
    void poll();
    return () => {
      stopped = true;
      window.clearInterval(timer);
    };
  }, [hasActiveInstall, id]);

  useEffect(() => {
    for (const job of Object.values(installJobs)) {
      if (job.state !== "completed" && job.state !== "failed") continue;
      const key = `${job.profileId}:${job.startedAt}`;
      if (!requestedInstallsRef.current.has(key) || notifiedInstallsRef.current.has(key)) {
        continue;
      }
      notifiedInstallsRef.current.add(key);
      if (job.state === "completed") {
        toast.success("适配器镜像已就绪");
      } else {
        toast.error(safeConnectionText(job.error ?? job.message ?? "适配器安装失败"));
        setInstallOutput(job.error ?? job.message);
      }
      void fetchAcpAdapterStatus({ spaceId: id }).then(setAdapterStatuses).catch(() => undefined);
    }
  }, [id, installJobs]);

  function commit(next: AcpAgentConfig, immediate = false) {
    configRef.current = next;
    setConfig(next);
    if (immediate) saveNow(next);
    else schedule(next);
  }

  /** 敏感字段编辑只改本地状态：每个按键都触发防抖保存会把没输完的 key 存库。 */
  function commitLocal(next: AcpAgentConfig) {
    configRef.current = next;
    setConfig(next);
  }

  function patch(fn: (prev: AcpAgentConfig) => AcpAgentConfig, immediate = false) {
    const current = configRef.current;
    if (!current) return;
    commit(fn(current), immediate);
  }

  function upsert(setup: AcpAgentSetup, immediate = false) {
    patch((prev) => ({ ...prev, agents: { ...prev.agents, [setup.id]: setup } }), immediate);
  }

  function upsertLocal(setup: AcpAgentSetup) {
    const current = configRef.current;
    if (!current) return;
    commitLocal({
      ...current,
      agents: { ...current.agents, [setup.id]: setup },
    });
  }

  function openTerminal(profile: AcpPublicProfile) {
    const setup = acpManualSetupCommand(profile.id);
    loginWindow.prepare(setup.command[1] === "login" || acpAdapterId(profile.id) === "claude-code");
    setTerminalProfile(profile.displayName || profile.id);
    setTerminalProfileId(profile.id);
    setTerminalOpen(true);
  }

  async function addProfile(profile: AcpPublicProfile, mode: AcpSetupMode, routed = false) {
    if (creating) return;
    setCreating(true);
    try {
      const instance = await addAcpInstance(id, profile.id, mode, routed, getAdapterInstallInfo(profile.id).status?.pinnedVersion);
      await load();
      setGuideId(instance);
    } catch (error) {
      toast.error(safeConnectionText(error instanceof Error ? error.message : String(error)));
    } finally {
      setCreating(false);
    }
  }

  useEffect(() => {
    if (!guideId || !config) return;
    const profile = profiles.find(p => p.id === guideId);
    const setup = config.agents[guideId];
    if (!profile || !setup || !setup.enabled || selectedId) return;
    setSelectedId(guideId);
    const adapter = acpAdapterId(guideId);
    if (setup.modelProvider === "native" && setup.setupMode !== "api_key" && adapter !== "codex" && adapter !== "claude-code" && acpManualSetupCommand(adapter).command[0] !== "bash") {
      openTerminal(profile);
    }
  }, [config, guideId, profiles, selectedId]);

  async function handleInstall(profileId: string, isUpdate = false, isRebuild = false) {
    setInstallOutput(null);
    const optimisticStartedAt = new Date().toISOString();
    setInstallJobs((current) => ({
      ...current,
      [profileId]: {
        profileId,
        state: "queued",
        percent: null,
        downloadedBytes: 0,
        totalBytes: 0,
        message: isRebuild ? "正在提交重建任务…" : "正在提交安装任务…",
        startedAt: optimisticStartedAt,
        updatedAt: optimisticStartedAt,
      },
    }));
    try {
      const version = isUpdate
        ? (adapterStatuses.find((status) => status.profileId === profileId)?.latest ?? undefined)
        : undefined;
      const result = await installAcpAdapter({ spaceId: id }, profileId, {
        version,
        update: isUpdate,
        rebuild: isRebuild,
      });
      const job = result.install;
      requestedInstallsRef.current.add(`${job.profileId}:${job.startedAt}`);
      setInstallJobs((current) => ({ ...current, [job.profileId]: job }));
      if (job.state !== "completed") toast.info("正在准备适配器镜像");
    } catch (err) {
      setInstallJobs((current) => {
        if (current[profileId]?.startedAt !== optimisticStartedAt) return current;
        const next = { ...current };
        delete next[profileId];
        return next;
      });
      const msg = err instanceof Error ? err.message : String(err);
      setInstallOutput(msg);
      toast.error(safeConnectionText(msg));
    }
  }

  /**
   * Re-reads the registry index with `refresh=1`. The plain `load()` path is
   * served from a 6h-TTL cache, so without this a freshly published version
   * stays invisible for hours and the "更新" button never appears.
   */
  async function handleCheckUpdates() {
    setCheckingUpdates(true);
    try {
      const next = await fetchAcpAdapterStatus({ spaceId: id }, { refresh: true });
      setAdapterStatuses(next);
      const count = next.filter((a) => a.updateAvailable).length;
      if (count > 0) toast.success(`发现 ${count} 个适配器有更新`);
      else toast.info("所有适配器均为最新版本");
    } catch (err) {
      toast.error(safeConnectionText(err));
    } finally {
      setCheckingUpdates(false);
    }
  }

  function getAdapterInstallInfo(profileId: string) {
    // Match on `profileId`, never on `id`. For 12 of 42 registry agents the
    // registry id differs from the profile id (`claude-code` vs
    // `claude-code-acp`), so comparing against `id` silently missed and the
    // adapter rendered as "not installed" with a button that POSTed to a
    // nonexistent id.
    const status = adapterStatuses.find(
      (a) => a.profileId === acpAdapterId(profileId),
    );
    return { status };
  }

  if (!config) {
    if (loadError) {
      return (
        <div className="space-y-4">
          <div className="flex items-center justify-between gap-4 rounded-[6px] border bg-card p-4">
            <p className="min-w-0 flex-1 break-words text-sm text-muted-foreground">{safeConnectionText(loadError)}</p>
            <Button type="button" variant="outline" size="sm" onClick={() => void load()}>
              重试
            </Button>
          </div>
        </div>
      );
    }
    return <PageLoading />;
  }

  const catalog = profiles.length
    ? profiles
    : Object.values(config.agents).map((s) => publicProfileForSetup(s));
  const selectedProfile = selectedId ? (catalog.find((p) => p.id === selectedId) ?? null) : null;
  const selectedAdapter = acpAdapterId(selectedId ?? "");
  const accounts = catalog.filter(p => config.agents[p.id]);
  const accountsFor = (id: string) => accounts.filter(p => acpAdapterId(p.id) === id);
  const adapters = catalog.filter(p => p.managed && p.id === acpAdapterId(p.id))
    .map(p => lookupBuiltinAcpProfile(p.id) ?? p);
  const installed = [...adapters.filter(p => accountsFor(p.id).length || installJobs[p.id] || getAdapterInstallInfo(p.id).status?.imageReady),
    ...accounts.filter(p => !p.managed)];
  const choices = adapters.filter(p => `${p.id} ${p.displayName}`.toLowerCase().includes(search.trim().toLowerCase()));
  const adapter = adapters.find(p => p.id === adapterId);
  const registry = adapter && acpAgentByProfile(adapter.id);
  const job = adapter && installJobs[adapter.id];
  const preparing = job?.state === "queued" || job?.state === "pulling";
  const ready = Boolean(adapter && (getAdapterInstallInfo(adapter.id).status?.imageReady || (job?.state === "completed" && requestedInstallsRef.current.has(`${adapter.id}:${job.startedAt}`))));
  const members = adapter ? accountsFor(adapter.id) : [];
  const openAdapter = (profile: AcpPublicProfile, download = false) => {
    if (!profile.managed) { setSelectedId(profile.id); return; }
    setAdding(false);
    setAdapterId(profile.id);
    setAccountsOpen(false);
    if (download) void handleInstall(profile.id);
  };
  const selectedSetup: AcpAgentSetup = selectedProfile
    ? (config.agents[selectedProfile.id] ?? defaultSetupForProfile(selectedProfile))
    : parseAcpAgentSetup("_unused", { enabled: false, setupMode: "api_key" });

  const supportsZakura = selectedProfile ? supportsAcpZakuraRoute(selectedProfile) : false;
  const modelProvider =
    supportsZakura && selectedSetup.modelProvider === "zakura" ? "zakura" : "native";
  const manualCommand = selectedProfile ? acpManualSetupCommand(selectedProfile.id) : null;

  const enabledOptions = Object.values(config.agents)
    .filter((a) => a.enabled)
    .map((a) => ({
      value: a.id,
      label: a.displayName || catalog.find((p) => p.id === a.id)?.displayName || a.id,
    }));

  return (
    <div className="space-y-4">
      {status !== "idle" && <SettingsSaveIndicator status={status} error={error && safeConnectionText(error)} />}
      <ConfigErrorBanner error={configError} />

      <SpaceSettingsSection>
        <SettingsRow
          label="新对话默认执行方"
        >
          <Select
            value={config.defaultRuntime || ZAKURA_RUNTIME_ID}
            onValueChange={(v) => {
              if (!v) return;
              patch((p) => ({ ...p, defaultRuntime: v }), true);
            }}
            items={[{ value: ZAKURA_RUNTIME_ID, label: "Zakura" }, ...enabledOptions]}
          >
            <SelectTrigger aria-label="新对话默认执行方" className="w-48">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value={ZAKURA_RUNTIME_ID}>Zakura</SelectItem>
              {enabledOptions.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </SettingsRow>
      </SpaceSettingsSection>

      <SpaceSettingsSection
        title="ACP 代理"
        action={
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="ghost"
              size="sm"
              onClick={handleCheckUpdates}
              disabled={checkingUpdates}
            >
              <RefreshCw className={cn("size-3.5", checkingUpdates && "animate-spin")} />
              {checkingUpdates ? "检查中…" : "检查更新"}
            </Button>
            <Button
              variant="outline"
              size="sm"
              onClick={() => { setSearch(""); setAdding(true); }}
              disabled={creating || status === "dirty" || status === "saving"}
            >
              <Plus className="size-3.5" />
              添加 ACP
            </Button>
          </div>
        }
      >
        <div className="divide-y">
          {!installed.length && <p className="py-6 text-sm text-muted-foreground">点击「添加 ACP」下载镜像，然后在「管理账户」中登录。</p>}
          {installed.map((profile) => {
            const { status: adapterStatus } = getAdapterInstallInfo(profile.id);
            const installJob = installJobs[profile.id];
            const isInstalling =
              installJob?.state === "queued" || installJob?.state === "pulling";
            const count = accountsFor(profile.id).length;

            return (
              <div
                key={profile.id}
                className="relative flex flex-wrap items-center gap-3 py-3 hover:bg-muted"
              >
                <button
                  type="button"
                  className="absolute inset-0 rounded-[6px] focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  aria-label={profile.displayName}
                  onClick={() => openAdapter(profile)}
                />
                <RuntimeIcon id={profile.id} className="pointer-events-none size-4 text-muted-foreground" />
                <span className="pointer-events-none min-w-0 flex-1 basis-40">
                  <span className="block truncate text-sm font-medium">
                    {profile.displayName || profile.id}
                  </span>
                  <span className="block text-xs text-muted-foreground">
                    {profile.managed ? `${count} 个账户 · ${isInstalling ? "正在下载" : adapterStatus?.imageReady ? "镜像已就绪" : adapterStatus?.imageReady === false ? "待下载" : "镜像待检查"}` : "自定义命令"}
                  </span>
                </span>
                <div className="pointer-events-none flex shrink-0 items-center gap-2">
                  {isInstalling ? (
                    <Loader2 className="size-3.5 animate-spin text-muted-foreground" />
                  ) : null}
                  <ChevronRight className="pointer-events-none size-4 text-muted-foreground/60" />
                </div>
                {installJob &&
                (installJob.state === "queued" ||
                  installJob.state === "pulling" ||
                  installJob.state === "failed") ? (
                  <div className="relative z-10 w-full">
                    <ProgressLinear
                      value={installJob.percent ?? undefined}
                      indeterminate={
                        installJob.state !== "failed" && installJob.percent == null
                      }
                      barClassName={installJob.state === "failed" ? "bg-destructive" : undefined}
                    />
                    <p
                      className={cn(
                        "mt-1 break-words text-sm text-muted-foreground",
                        installJob.state === "failed" && "text-destructive",
                      )}

                    >
                      {installJob.state === "failed"
                        ? safeConnectionText(installJob.error || installJob.message)
                        : `${safeConnectionText(installJob.message)}${
                            installJob.totalBytes > 0
                              ? ` · ${formatBytes(installJob.downloadedBytes)} / ${formatBytes(
                                  installJob.totalBytes,
                                )}`
                              : ""
                          }`}
                    </p>
                  </div>
                ) : null}
              </div>
            );
          })}
        </div>
      </SpaceSettingsSection>

      <Dialog open={adding} onOpenChange={open => { if (!creating) setAdding(open); }}>
        <DialogContent className="flex max-h-[85dvh] flex-col gap-3 overflow-hidden rounded-md sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>添加 ACP</DialogTitle>
            <DialogDescription>先准备镜像，再管理账户。同一代理只需下载一次。</DialogDescription>
          </DialogHeader>
          <Input aria-label="搜索 ACP" placeholder="搜索代理" value={search} onChange={e => setSearch(e.target.value)} />
          <div className="min-h-0 divide-y overflow-y-auto" aria-busy={creating}>
            {!choices.length && <p className="py-5 text-sm text-muted-foreground">未找到匹配的代理</p>}
            {choices.map(profile => {
              const count = accountsFor(profile.id).length;
              const cached = getAdapterInstallInfo(profile.id).status?.imageReady;
              const active = ["pulling", "queued"].includes(installJobs[profile.id]?.state ?? "");
              return <div key={profile.id} className="flex items-center gap-3 py-3 pr-1">
                <RuntimeIcon id={profile.id} className="size-4 shrink-0" />
                <div className="min-w-0 flex-1">
                  <div className="truncate text-sm font-medium">{profile.displayName}</div>
                  <div className="text-xs text-muted-foreground">{getAdapterInstallInfo(profile.id).status?.imageReady ? "镜像已就绪" : "自动准备镜像"}{count ? ` · 已添加 ${count} 个` : ""}</div>
                </div>
                <Button size="sm" variant="outline" onClick={() => openAdapter(profile, !cached && !active)}>
                  {cached ? "打开" : active ? "查看进度" : <><Download className="size-3.5" />下载镜像</>}
                </Button>
              </div>;
            })}
          </div>
          <DialogFooter><Button variant="ghost" disabled={creating} onClick={() => { setAdding(false); setCustomDialogOpen(true); }}>添加自定义命令</Button></DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={Boolean(adapter && !selectedId)} onOpenChange={open => {
        if (!open && !creating) { setAdapterId(null); setAccountsOpen(false); }
      }}>
        {adapter && <DialogContent className="max-h-[85dvh] gap-4 overflow-y-auto sm:max-w-md">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2 pr-5">
              {accountsOpen ? <Button variant="ghost" size="icon" aria-label="返回代理详情" onClick={() => setAccountsOpen(false)}><ArrowLeft /></Button> : <RuntimeIcon id={adapter.id} />}
              {adapter.displayName}{accountsOpen && " · 管理账户"}
            </DialogTitle>
            <DialogDescription>{accountsOpen ? "账户分别保存登录信息和会话文件。在新对话中展开代理即可选择账户。" : adapter.description || "管理适配器镜像和登录账户"}</DialogDescription>
          </DialogHeader>
          {!accountsOpen ? <>
            <div className="flex items-center justify-between gap-3 border-y py-3">
              <div className="min-w-0 space-y-1">
                <div className="text-sm font-medium">{preparing ? "正在下载镜像" : ready ? "镜像已就绪" : job?.state === "failed" ? "下载失败" : "镜像未就绪"}</div>
                <div className="break-all font-mono text-xs text-muted-foreground">{getAdapterInstallInfo(adapter.id).status?.image ?? registry?.image}</div>
              </div>
              <Button size="sm" variant="outline" disabled={preparing} onClick={() => void handleInstall(adapter.id, false, ready)}>
                {preparing ? <Loader2 className="animate-spin" /> : ready ? <RefreshCw /> : <Download />}{ready ? "重新下载" : "下载镜像"}
              </Button>
            </div>
            {preparing && <ProgressLinear value={job?.percent ?? undefined} indeterminate={job?.percent == null} />}
            {job?.state === "failed" && <p role="alert" className="break-words text-xs text-destructive">{safeConnectionText(job.error || job.message)}</p>}
            <Button variant="ghost" className="h-10 w-full justify-start" disabled={!ready && !members.length} onClick={() => setAccountsOpen(true)}>
              <Users />管理账户<span className="ml-auto text-muted-foreground">{members.length}</span><ChevronRight />
            </Button>
          </> : <>
            <div className="divide-y">
              {members.length === 0 && <p className="py-4 text-center text-sm text-muted-foreground">还没有账户，选择下方方式添加。</p>}
              {members.map(member => {
                const setup = config.agents[member.id]!;
                return <button key={member.id} type="button" className="flex w-full items-center gap-2 rounded-sm px-1 py-3 text-left hover:bg-muted" onClick={() => setSelectedId(member.id)}>
                  <span className="min-w-0 flex-1">
                    <span className="block truncate text-sm font-medium">{setup.displayName || member.displayName}</span>
                    <span className="block text-xs text-muted-foreground">
                      {setup.modelProvider === "zakura" ? "Zakura 路由" : setupModeItems([setup.setupMode])[0]?.label}
                      {members.some(m => m.id !== member.id && m.displayName === member.displayName) && ` · ${member.id.slice(-6)}`}
                      {!setup.enabled ? " · 已停用" : rowState(member, setup) === "on_needs_config" ? " · 待配置" : ""}
                    </span>
                  </span>
                  {config.defaultRuntime === member.id && <span className="text-xs text-muted-foreground">默认</span>}<ChevronRight className="size-4" />
                </button>;
              })}
            </div>
            <div className="space-y-2 border-t pt-3">
              <h3 className="text-sm font-medium">添加账户</h3>
              <div className="flex flex-wrap gap-2">
                {setupModeItems(adapter.setupModes).sort((a,b) => Number(b.value === registry?.ui?.primary) - Number(a.value === registry?.ui?.primary)).map(item => {
                  const flow = registry?.ui?.flows.find(f => f.mode === item.value);
                  return <Button key={item.value} size="sm" variant={registry?.ui?.primary === item.value ? "default" : "outline"} disabled={!ready || preparing || creating || status === "saving" || status === "dirty"} onClick={() => void addProfile(adapter, item.value as AcpSetupMode)}>
                    <Plus />{flow?.label || item.label}
                  </Button>;
                })}
                {supportsAcpZakuraRoute(adapter) && <Button size="sm" variant="outline" disabled={!ready || preparing || creating || status === "saving" || status === "dirty"} onClick={() => void addProfile(adapter, "api_key", true)}><Plus />Zakura 路由</Button>}
              </div>
              {!ready && <p className="text-xs text-muted-foreground">请先返回代理详情下载镜像。</p>}
            </div>
          </>}
        </DialogContent>}
      </Dialog>

      <Sheet
        open={Boolean(selectedProfile)}
        onOpenChange={(open) => {
          if (!open) { setSelectedId(null); setGuideId(null); }
        }}
      >
        <SheetContent className="flex flex-col gap-0 overflow-y-auto p-0 data-[side=right]:w-full sm:max-w-xl">
          <SheetHeader className="sticky top-0 z-10 shrink-0 border-b border-border/60 bg-popover px-5 py-4 pr-12">
            <div className="flex items-center justify-between gap-2">
              <SheetTitle className="truncate">
                {selectedProfile?.displayName || selectedProfile?.id || "ACP 代理"}
              </SheetTitle>
              {status !== "idle" && <SettingsSaveIndicator status={status} error={error && safeConnectionText(error)} />}
            </div>
            <SheetDescription className={selectedProfile?.description ? "text-xs" : "sr-only"}>
              {selectedProfile?.description || "配置 ACP Agent 的模型路由、登录凭据与启动参数"}
            </SheetDescription>
          </SheetHeader>

          {selectedProfile ? (
            <>
              <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-4">
                {registry?.ui?.flows.filter(flow => flow.mode === (modelProvider === "zakura" ? "route" : selectedSetup.setupMode)).map(flow => (
                  <ol key={flow.mode} className="list-inside list-decimal space-y-1 text-sm text-muted-foreground">
                    {(selectedAdapter === "claude-code" && flow.mode === "oauth"
                      ? ["点击登录，在浏览器中授权 Claude，或填写已有的订阅令牌", "返回后在新会话确认账号"]
                      : flow.steps).map(step => <li key={step}>{step}</li>)}
                  </ol>
                ))}
                <div className="divide-y divide-border/60">
                  <SettingsRow label="显示名称" description="自定义名称对空间成员可见。留空使用自动名称，改名不会影响已有对话。">
                    <Input className="max-w-72" aria-label="显示名称" maxLength={80} placeholder={selectedProfile.displayName}
                      value={selectedSetup.displayName ?? ""} onChange={e => upsert({ ...selectedSetup, displayName: e.target.value })} />
                  </SettingsRow>
                  <SettingsRow
                    label="启用代理"
                  >
                    <Switch
                      checked={selectedSetup.enabled}
                      aria-label={`启用 ${selectedProfile.displayName}`}
                      onCheckedChange={(enabled) => {
                        upsert({ ...selectedSetup, enabled }, true);
                      }}
                    />
                  </SettingsRow>

                  <SettingsRow
                    label="模型来源"
                    description="Zakura 路由会覆盖 Agent 自身模型设置"
                  >
                    <Select
                      value={modelProvider}
                      onValueChange={(value) => {
                        if (value === "native" || (value === "zakura" && supportsZakura)) {
                          upsert({ ...selectedSetup, modelProvider: value }, true);
                        }
                      }}
                      items={[
                        { value: "native", label: "Agent 自身" },
                        ...(supportsZakura ? [{ value: "zakura", label: "Zakura 路由" }] : []),
                      ]}
                    >
                      <SelectTrigger aria-label="模型来源" className="w-44">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="native">Agent 自身</SelectItem>
                        {supportsZakura ? <SelectItem value="zakura">Zakura 路由</SelectItem> : null}
                      </SelectContent>
                    </Select>
                  </SettingsRow>

                  {modelProvider === "zakura" ? (
                    <SettingsRow
                      label="模型"
                    >
                      <Input
                        className="max-w-72 font-mono"
                        aria-label="模型" placeholder="留空使用默认路由"
                        value={selectedSetup.managed.model ?? ""}
                        onChange={(e) =>
                          upsert({
                            ...selectedSetup,
                            managed: { ...selectedSetup.managed, model: e.target.value },
                          })
                        }
                      />
                    </SettingsRow>
                  ) : null}

                  {modelProvider !== "zakura" ? (
                    <SettingsRow label="登录方式">
                      <Select
                        value={selectedSetup.setupMode}
                        onValueChange={(v) => {
                          if (v === "api_key" || v === "oauth" || v === "self") {
                            upsert({ ...selectedSetup, setupMode: v }, true);
                          }
                        }}
                        items={setupModeItems(selectedProfile.setupModes)}
                      >
                        <SelectTrigger aria-label="登录方式" className="w-44">
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          {setupModeItems(selectedProfile.setupModes).map((item) => (
                            <SelectItem key={item.value} value={item.value}>
                              {item.label}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                    </SettingsRow>
                  ) : null}

                  {modelProvider !== "zakura" && selectedSetup.setupMode === "api_key"
                    ? selectedProfile.managedFields
                        .filter((field) => field.id !== "oauth_token")
                        .map((field) => (
                          <ManagedFieldRow
                            key={field.id}
                            field={field}
                            setup={selectedSetup}
                            onSensitiveChange={(value) =>
                              upsertLocal({
                                ...selectedSetup,
                                managed: { ...selectedSetup.managed, [field.id]: value },
                              })
                            }
                            onSensitiveCommit={() => {
                              const current = configRef.current;
                              if (current) saveNow(current);
                            }}
                            onChange={(value) =>
                              upsert({
                                ...selectedSetup,
                                managed: { ...selectedSetup.managed, [field.id]: value },
                              })
                            }
                          />
                        ))
                    : null}

                  {!selectedProfile.managed ? (
                    <>
                      <SettingsRow label="命令">
                        <Input
                          className="max-w-72 font-mono"
                          aria-label="命令"
                          value={selectedSetup.command ?? ""}
                          onChange={(e) => upsert({ ...selectedSetup, command: e.target.value })}
                        />
                      </SettingsRow>
                      <SettingsRow label="参数" description="空格分隔；含空格的参数用引号包裹">
                        <Input
                          className="max-w-72 font-mono"
                          aria-label="参数"
                          type={safeConnectionText((selectedSetup.args ?? []).join(" ")) === (selectedSetup.args ?? []).join(" ") ? "text" : "password"}
                          value={(selectedSetup.args ?? [])
                            .map((a) => (/\s/.test(a) ? `"${a}"` : a))
                            .join(" ")}
                          onChange={(e) =>
                            upsert({
                              ...selectedSetup,
                              args: splitShellArgs(e.target.value),
                            })
                          }
                        />
                      </SettingsRow>
                    </>
                  ) : null}
                </div>

                {!supportsZakura ? (
                  <p className="text-xs text-muted-foreground">
                    此 Agent 使用厂商专用协议，当前 Zakura Gateway 仅提供 OpenAI 兼容接口，请使用 Agent 自身配置。
                  </p>
                ) : null}

                {modelProvider !== "zakura" && selectedSetup.setupMode === "oauth" ? (
                  <div className="space-y-3">
                    {selectedAdapter === "claude-code" ? (
                      <>
                        <p className="text-xs text-muted-foreground">
                          可直接登录 Claude 账号，也可在本机运行 <span className="font-mono">claude setup-token</span> 后粘贴令牌。已填写的令牌优先使用。
                        </p>
                        {selectedProfile.managedFields
                          .filter((field) => field.id === "oauth_token")
                          .map((field) => (
                            <ManagedFieldRow
                              key={field.id}
                              field={field}
                              setup={selectedSetup}
                              onSensitiveChange={(value) =>
                                upsertLocal({
                                  ...selectedSetup,
                                  managed: { ...selectedSetup.managed, [field.id]: value },
                                })
                              }
                              onSensitiveCommit={() => {
                                const current = configRef.current;
                                if (current) saveNow(current);
                              }}
                              onChange={() => undefined}
                            />
                          ))}
                      </>
                    ) : null}
                    {selectedAdapter === "codex" ? (
                      <CodexDevicePanel
                        key={`${id}:${selectedProfile.id}:${authRecoveryVersion}`}
                        profileId={selectedProfile.id}
                        autoStart={guideId === selectedProfile.id}
                        onCheckAccount={reason => { if (reason === "success") void load(); }}
                        agentId={{ spaceId: id }}
                      />
                    ) : null}
                    {(selectedAdapter !== "claude-code" || !selectedSetup.managed.oauth_token?.trim()) &&
                    selectedAdapter !== "codex" &&
                    manualCommand ? (
                      <div className="flex flex-wrap items-center justify-between gap-3 border-t pt-3">
                        <p className="min-w-0 text-xs text-muted-foreground">
                          登录时自动启动{" "}
                          <span className="font-mono text-foreground">{manualCommand.display}</span>{" "}
                          并按官方提示完成授权。
                          {selectedAdapter === "pi" || selectedAdapter === "gemini-cli" ? "授权后输入 /quit 退出 CLI，确认保存登录。" : ""}
                        </p>
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          className="shrink-0"
                          onClick={() => openTerminal(selectedProfile)}
                        >
                          <Terminal className="size-3.5" />
                          登录
                        </Button>
                      </div>
                    ) : null}
                    {selectedAdapter === "claude-code" ? (
                      <p className="text-xs text-muted-foreground">
                        也可在对话中通过 ACP 协议完成登录。
                      </p>
                    ) : selectedAdapter === "codex" ? (
                      <p className="text-xs text-muted-foreground">
                        也可在对话界面直接通过设备码完成登录。
                      </p>
                    ) : null}
                  </div>
                ) : null}

                {modelProvider !== "zakura" &&
                selectedSetup.setupMode === "self" &&
                manualCommand ? (
                  <div className="flex flex-wrap items-center justify-between gap-3 border-t pt-3">
                    <p className="text-xs text-muted-foreground">
                      登录凭据保存在工作区卷中。终端会自动运行{" "}
                      <span className="font-mono text-foreground">{manualCommand.display}</span>，登录一次即可。
                    </p>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="shrink-0"
                      onClick={() => openTerminal(selectedProfile)}
                    >
                      <Terminal className="size-3.5" />
                      登录
                    </Button>
                  </div>
                ) : null}

                <div className="border-t border-border/60 pt-4">
                  <AcpAuthRecoveryPanel
                    key={`${id}:${selectedProfile.id}`}
                    spaceId={id}
                    profileId={selectedProfile.id}
                    onReconciled={() => setAuthRecoveryVersion((version) => version + 1)}
                  />
                </div>
              </div>

                <SheetFooter className="mt-auto shrink-0 flex-row items-center justify-between border-t border-border/60 px-5 py-3.5">
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                    onClick={() => {
                      void (async () => {
                        const ok = await confirm({
                          title: `移除「${selectedProfile.displayName}」？`,
                          description: "该配置将无法继续用于旧对话。聊天记录和镜像会保留。如需以后继续使用，请改为停用。",
                          confirmLabel: "删除",
                          destructive: true,
                        });
                        if (!ok) return;
                        patch((prev) => {
                          const agents = { ...prev.agents };
                          delete agents[selectedProfile.id];
                          return { ...prev, agents, defaultRuntime: prev.defaultRuntime === selectedProfile.id ? ZAKURA_RUNTIME_ID : prev.defaultRuntime };
                        }, true);
                        setGuideId(null);
                        setSelectedId(null);
                      })();
                    }}
                  >
                    <Trash2 className="size-3.5" />
                    删除
                  </Button>
                </SheetFooter>
            </>
          ) : null}
        </SheetContent>
      </Sheet>

      <Dialog
        open={Boolean(installOutput)}
        onOpenChange={(open) => {
          if (!open) setInstallOutput(null);
        }}
      >
        <DialogContent className="rounded-[6px] shadow-none overflow-y-auto [overflow-wrap:anywhere] sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>安装日志</DialogTitle>
            <DialogDescription className="sr-only">
              ACP 适配器镜像拉取与安装输出
            </DialogDescription>
          </DialogHeader>
          <pre className="max-h-[60vh] overflow-auto rounded-[6px] bg-surface-2 p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap">
            {safeConnectionText(installOutput)}
          </pre>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setInstallOutput(null)}>
              关闭
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={customDialogOpen} onOpenChange={setCustomDialogOpen}>
        <DialogContent className="rounded-[6px] shadow-none overflow-y-auto [overflow-wrap:anywhere] sm:max-w-md">
          <DialogHeader>
            <DialogTitle>添加自定义 ACP 命令</DialogTitle>
            <DialogDescription>
              输入工作区内可执行命令的标识，仅支持小写字母、数字、点、下划线与连字符。
            </DialogDescription>
          </DialogHeader>
          <form
            className="space-y-4"
            onSubmit={(e) => {
              e.preventDefault();
              const nextId = customId.trim().toLowerCase();
              if (!/^[a-z0-9][a-z0-9._-]{0,47}$/.test(nextId)) {
                toast.error("标识不合法");
                return;
              }
              if (config.agents[nextId] || acpAdapterId(nextId) !== nextId || catalog.some((p) => p.id === nextId)) {
                toast.error("该标识已存在");
                return;
              }
              upsert(
                {
                  id: nextId,
                  enabled: true,
                  setupMode: "self",
                  displayName: nextId,
                  command: nextId,
                  args: [],
                  managed: {},
                },
                true,
              );
              setCustomId("");
              setCustomDialogOpen(false);
              setSelectedId(nextId);
            }}
          >
            <div className="space-y-2">
              <Label htmlFor="acp-custom-id">命令标识</Label>
              <Input
                id="acp-custom-id"
                className="font-mono"
                value={customId}
                onChange={(e) => setCustomId(e.target.value)}
                placeholder="my-cli"
                autoFocus
                required
              />
            </div>
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                onClick={() => setCustomDialogOpen(false)}
              >
                取消
              </Button>
              <Button type="submit" disabled={!customId.trim()}>
                添加
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>

      <WorkspaceTerminalDialog
        loginWindow={loginWindow}
        ticketPath={terminalProfileId ? `/api/spaces/${encodeURIComponent(id)}/acp/agents/${encodeURIComponent(terminalProfileId)}/terminal-ticket` : undefined}
        request={terminalProfileId ? { profileId: terminalProfileId, profileName: terminalProfile } : undefined}
        open={terminalOpen}
        onExit={code => { if (code === 0) { setTerminalOpen(false); toast.success("登录已保存"); void load(); } }}
        onOpenChange={setTerminalOpen}
      />
    </div>
  );
}

/** 保存响应中的敏感字段是掩码；本地正在编辑（非掩码值）时保留本地展示。 */
function preserveEditingSecrets(local: AcpAgentConfig, server: AcpAgentConfig): AcpAgentConfig {
  const agents: Record<string, AcpAgentSetup> = {};
  for (const [agentId, serverSetup] of Object.entries(server.agents)) {
    const localSetup = local.agents[agentId];
    if (!localSetup) {
      agents[agentId] = serverSetup;
      continue;
    }
    const managed: Record<string, string> = {};
    for (const [key, serverValue] of Object.entries(serverSetup.managed)) {
      const localValue = localSetup.managed[key];
      managed[key] =
        isMaskedAcpSecret(serverValue) && localValue && !isMaskedAcpSecret(localValue)
          ? localValue
          : serverValue;
    }
    agents[agentId] = { ...serverSetup, managed };
  }
  return { ...server, agents };
}

/**
 * configJson 损坏时服务端只能返回空配置（页面显示为「全部未配置」）。
 * 显式提醒用户，避免误以为配置丢失；任意一次保存都会重写为合法 JSON。
 */
function ConfigErrorBanner({ error }: { error: string | null }) {
  if (!error) return null;
  return (
    <div className="flex items-start justify-between gap-4 rounded-lg border border-border bg-muted/40 px-3 py-2.5">
      <p className="min-w-0 text-xs text-muted-foreground">
        Agent 配置文件解析失败（{safeConnectionText(error)}），下方显示的是空配置。原数据可能仍在；
        修改任意设置并保存即可重写为合法配置；如需找回原内容请联系管理员检查数据库。
      </p>
    </div>
  );
}

/** 引号感知的参数切分：`--flag "a b" c` → ["--flag", "a b", "c"]。 */
function splitShellArgs(input: string): string[] {
  const out: string[] = [];
  const re = /"([^"]*)"|'([^']*)'|(\S+)/g;
  let match: RegExpExecArray | null;
  while ((match = re.exec(input))) {
    const value = match[1] ?? match[2] ?? match[3] ?? "";
    if (value) out.push(value);
  }
  return out;
}

/**
 * 表单字段行。普通字段随输入防抖保存；敏感字段（API key / token）只在
 * 失焦时保存——防抖期间每个按键都会把未输完的 key 写进数据库。
 */
function ManagedFieldRow({
  field,
  setup,
  onChange,
  onSensitiveChange,
  onSensitiveCommit,
}: {
  field: AcpManagedField;
  setup: AcpAgentSetup;
  onChange: (value: string) => void;
  onSensitiveChange: (value: string) => void;
  onSensitiveCommit: () => void;
}) {
  const sensitive = field.type === "password" || field.sensitive === true;
  const value = setup.managed[field.id] ?? "";
  return (
    <SettingsRow
      label={field.required ? `${field.label} *` : field.label}
      description={field.help}
    >
      <Input
        aria-label={field.label}
        type={sensitive ? "password" : "text"}
        inputMode={field.type === "url" ? "url" : undefined}
        className="max-w-72"
        placeholder={field.placeholder}
        value={value}
        autoComplete="off"
        onChange={(e) => (sensitive ? onSensitiveChange(e.target.value) : onChange(e.target.value))}
        onBlur={() => {
          if (sensitive) onSensitiveCommit();
        }}
      />
    </SettingsRow>
  );
}

function defaultSetupForProfile(profile: AcpPublicProfile): AcpAgentSetup {
  const supportsZakura = supportsAcpZakuraRoute(profile);
  const defaultMode: AcpSetupMode = supportsZakura
    ? "api_key"
    : (profile.setupModes[0] ?? "api_key");
  return parseAcpAgentSetup(profile.id, {
    enabled: false,
    setupMode: defaultMode,
    ...(supportsZakura ? { modelProvider: "zakura" } : {}),
  });
}

function rowState(
  profile: AcpPublicProfile,
  setup: AcpAgentSetup,
): "off_empty" | "off_configured" | "on_needs_config" | "on_ready" {
  const hasCredentials = Object.entries(setup.managed).some(([key, value]) => !key.startsWith("home_") && value.trim() !== "");
  if (!setup.enabled) return hasCredentials ? "off_configured" : "off_empty";
  return missingRequiredAcpField(profile, setup) ? "on_needs_config" : "on_ready";
}

function setupModeItems(modes: AcpSetupMode[]) {
  const labels: Record<AcpSetupMode, string> = {
    api_key: "API key",
    oauth: "OAuth",
    self: "容器内已登录",
  };
  return modes.map((value) => ({ value, label: labels[value] }));
}

function AcpAuthRecoveryPanel({ spaceId, profileId, onReconciled }: {
  spaceId: string;
  profileId: string;
  onReconciled: () => void;
}) {
  const [snapshot, setSnapshot] = useState<AcpAuthRecovery | null>(null);
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState<"check" | "recover" | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [reconciled, setReconciled] = useState(false);
  const request = useRef<AbortController | null>(null);
  const mounted = useRef(false);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      request.current?.abort();
    };
  }, []);

  const check = async () => {
    if (request.current) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy("check");
    setError(null);
    setConfirmed(false);
    setReconciled(false);
    setSnapshot((previous) => previous ? { ...previous, recoveryToken: undefined } : null);
    try {
      const next = await fetchAcpAuthRecovery(spaceId, profileId, controller.signal);
      if (!mounted.current || controller.signal.aborted) return;
      setSnapshot(next);
    } catch (err) {
      if (mounted.current && !controller.signal.aborted) setError(err instanceof Error ? err.message : String(err));
    } finally {
      if (request.current === controller) request.current = null;
      if (mounted.current && !controller.signal.aborted) setBusy(null);
    }
  };

  const recover = async () => {
    const authentication = snapshot?.authentication;
    const token = snapshot?.recoveryToken;
    if (request.current || !confirmed || !authentication || !token
      || !Number.isFinite(authentication.expiresAt) || authentication.expiresAt > Date.now()) return;
    const controller = new AbortController();
    request.current = controller;
    setBusy("recover");
    setError(null);
    try {
      const result = await acknowledgeAcpAuthRecovery(spaceId, profileId, token, controller.signal);
      if (!mounted.current || controller.signal.aborted) return;
      if (!result.reconciled) throw new Error("服务端尚未确认解除隔离");
      setSnapshot({ authentication: null });
      setConfirmed(false);
      setReconciled(true);
      onReconciled();
    } catch (err) {
      if (mounted.current && !controller.signal.aborted) {
        // Failed observation can rotate the server's CAS token. Require a new
        // check and a new operator confirmation, never replay the old token.
        setSnapshot((previous) => previous ? { ...previous, recoveryToken: undefined } : null);
        setConfirmed(false);
        setError(`恢复未确认：${err instanceof Error ? err.message : String(err)}。请重新检查状态。`);
      }
    } finally {
      if (request.current === controller) request.current = null;
      if (mounted.current && !controller.signal.aborted) setBusy(null);
    }
  };

  const authentication = snapshot?.authentication;
  const expired = !!authentication && Number.isFinite(authentication.expiresAt)
    && authentication.expiresAt <= Date.now();
  return (
    <div className="space-y-2 px-1">
      <div className="flex flex-wrap items-center gap-2">
        <p className="text-xs text-muted-foreground">认证操作异常时，由空间 owner / admin 检查恢复状态。</p>
        <Button type="button" variant="ghost" size="sm" disabled={!!busy} onClick={() => void check()}>
          {busy === "check" ? "正在检查…" : snapshot ? "重新检查状态" : "检查认证恢复状态"}
        </Button>
      </div>
      {authentication ? <>
        <p className="break-all text-xs text-muted-foreground">
          认证操作：{authentication.kind} · 原节点 {authentication.nodeId || "未知"} · 电脑 {authentication.computerId || "未知"}
        </p>
        <p className="text-xs text-muted-foreground">
          {expired ? "租约已到期，但不代表远端操作已经结束。" : "租约尚未到期或到期时间未知，暂不能恢复；到期后请重新检查。"}
          必须先确认原节点的旧登录、ACP 会话和凭据写入操作真实已结束。原节点离线或仍有 ACP / 登录容器时，服务端会拒绝恢复。
        </p>
        <p className="text-xs text-muted-foreground">恢复只解除认证隔离，保留现有凭据文件，不代表已成功登录；需要时请重新开始登录。</p>
        <div className="flex items-start gap-2">
          <Checkbox
            id={`acp-recovery-confirm-${profileId}`}
            className="mt-0.5"
            checked={confirmed}
            disabled={!!busy || !expired || !snapshot?.recoveryToken}
            onCheckedChange={(checked) => setConfirmed(Boolean(checked))}
          />
          <Label
            htmlFor={`acp-recovery-confirm-${profileId}`}
            className="text-xs leading-relaxed font-normal text-muted-foreground"
          >
            我已确认旧远端操作真实结束，并理解此操作不会删除凭据或完成登录。
          </Label>
        </div>
        <Button type="button" variant="outline" size="sm"
          disabled={!!busy || !expired || !confirmed || !snapshot?.recoveryToken} onClick={() => void recover()}>
          {busy === "recover" ? "正在验证并解除隔离…" : "确认解除认证隔离"}
        </Button>
      </> : snapshot ? <p className="text-xs text-muted-foreground" role="status">
        {reconciled ? "已解除认证隔离，现有凭据未改动。尚未重新登录，请按需开始新的登录。" : "当前没有待恢复的认证操作；这不表示登录成功。"}
      </p> : null}
      {error ? <p className="text-xs text-muted-foreground" role="alert">{error}</p> : null}
    </div>
  );
}

type DevicePanelOptions = {
  profileId?: string;
  autoStart?: boolean;
  disabled?: boolean;
  onCheckAccount?: (reason: "success" | "unknown") => void;
};

export function CodexDevicePanel({ agentId, ...options }: DevicePanelOptions & { agentId: AcpSettingsTarget }) {
  // Parent settings renders a fresh target object on every render. Key by its
  // identity so polling is stable, and switching Spaces unmounts all old work.
  const targetKey = typeof agentId === "string" ? `agent:${agentId}` : `space:${agentId.spaceId}`;
  return <CodexDeviceAttemptPanel key={`${targetKey}:${options.profileId}`} targetKey={targetKey} {...options} />;
}

function CodexDeviceAttemptPanel({ targetKey, onCheckAccount, disabled, profileId = "codex", autoStart }: DevicePanelOptions & { targetKey: string }) {
  const [snap, setSnap] = useState<AcpDeviceAttempt | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState<"load" | "start" | "node" | "cancel" | null>(null);
  const [nodeCode, setNodeCode] = useState("");
  const generation = useRef(0);
  const request = useRef<AbortController | null>(null);
  const mounted = useRef(false);
  const checked = useRef<string | null>(null);
  useEffect(() => {
    if (!snap || disabled || !onCheckAccount || !loginNeedsAccountCheck(snap) || checked.current === snap.attemptId) return;
    checked.current = snap.attemptId;
    onCheckAccount(snap.status === "success" ? "success" : "unknown");
  }, [snap, onCheckAccount, disabled]);
  const target = useCallback((): AcpSettingsTarget => targetKey.startsWith("space:")
    ? { spaceId: targetKey.slice(6) }
    : targetKey.slice(6), [targetKey]);

  useEffect(() => {
    mounted.current = true;
    const current = ++generation.current;
    const controller = new AbortController();
    request.current = controller;
    setBusy("load");
    void fetchAcpDeviceLogin(target(), profileId, controller.signal)
      .then((existing) => {
        if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
        if (existing) setSnap(existing);
      })
      .catch(() => {
        // Ignore initial probe failures (e.g. non-OAuth setup mode).
      })
      .finally(() => {
        if (request.current === controller) request.current = null;
        if (mounted.current && generation.current === current) setBusy(null);
      });
    return () => {
      mounted.current = false;
      generation.current += 1;
      request.current?.abort();
    };
  }, [target, profileId]);

  useEffect(() => {
    if (!snap || snap.status !== "pending" || error || busy) return;
    const attemptId = snap.attemptId;
    const current = generation.current;
    const controller = new AbortController();
    const delay = loginPollDelay(snap);
    if (delay === null) {
      setSnap(expiredLogin(snap));
      return;
    }
    const timer = window.setTimeout(() => {
      request.current = controller;
      void pollAcpDeviceLogin(target(), profileId, attemptId, controller.signal)
        .then((next) => {
          if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
          if (next.attemptId !== attemptId) throw new Error("设备登录尝试不匹配，请重试查询");
          setSnap((previous) => previous?.attemptId === attemptId ? next : previous);
        })
        .catch((err) => {
          if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
          const failure = classifyAcpAuthError(err);
          // A concurrent background poll may win the CAS or finish after the
          // browser times out. Re-read the same attempt only until its expiry.
          if (failure.kind === "conflict" || failure.kind === "timeout") {
            setSnap(loginPollDelay(snap) === null ? expiredLogin(snap) : { ...snap, nextPollAt: undefined });
            return;
          }
          setError(failure.message);
        })
        .finally(() => {
          if (request.current === controller) request.current = null;
        });
    }, delay);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
      if (request.current === controller) request.current = null;
    };
  }, [snap, error, busy, target, profileId]);

  const start = async (reauthorize = false, native = false) => {
    if (busy || request.current) return;
    const current = ++generation.current;
    const controller = new AbortController();
    request.current = controller;
    setBusy("start");
    setError(null);
    try {
      if (!native) {
        try {
          const next = await startAcpDeviceLogin(target(), profileId, controller.signal, reauthorize);
          if (mounted.current && !controller.signal.aborted && generation.current === current) setSnap(next);
          return;
        } catch (err) {
          if (classifyAcpAuthError(err).kind !== "server_region") throw err;
        }
      }
      if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
      setSnap(null);
      setBusy("node");
      await loginCodexOnNode(target(), profileId, controller.signal, setNodeCode);
      if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
      setSnap({ attemptId: `node-${current}`, status: "success", interval: 0, expiresAt: "" });
    } catch (err) {
      if (mounted.current && !controller.signal.aborted && generation.current === current) {
        const existing = await fetchAcpDeviceLogin(target(), profileId, controller.signal).catch(() => null);
        if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
        if (existing) {
          setSnap(existing);
          setError(null);
        } else {
          setError(describeAcpAuthError(err));
        }
      }
    } finally {
      if (request.current === controller) request.current = null;
      if (mounted.current && generation.current === current) {
        setNodeCode("");
        setBusy(null);
      }
    }
  };

  const prompted = useRef(false);
  useEffect(() => {
    if (!autoStart || disabled || busy || request.current || prompted.current || error || snap) return;
    prompted.current = true;
    void start();
  }, [autoStart, disabled, busy, error, snap]);

  const cancel = async () => {
    if (!snap || snap.status !== "pending" || busy) return;
    const attemptId = snap.attemptId;
    const current = ++generation.current;
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setBusy("cancel");
    setError(null);
    try {
      const result = await cancelAcpDeviceLogin(target(), profileId, attemptId, controller.signal);
      if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
      const confirmed = result.device;
      if (confirmed?.attemptId !== attemptId) throw new Error("服务端尚未确认取消");
      // A late cancellation can observe success or a write still in progress.
      // Only the latter may schedule one more status read.
      setSnap(confirmed);
      if (confirmed.status === "pending") toast.info("凭据正在保存，无法取消。正在等待保存结果。");
    } catch (err) {
      if (mounted.current && !controller.signal.aborted && generation.current === current) {
        // Keep the attempt, its code and retry controls until cancellation is
        // confirmed. Aborting a browser fetch does not cancel server-side work.
        setError(`取消未确认：${describeAcpAuthError(err)}`);
      }
    } finally {
      if (request.current === controller) request.current = null;
      if (mounted.current && generation.current === current) setBusy(null);
    }
  };

  const pending = snap?.status === "pending";
  const quarantined = snap?.code === "auth_outcome_unknown";
  const expiry = snap ? Date.parse(snap.expiresAt) : NaN;
  const onNode = busy === "node";
  const userCode = onNode ? nodeCode : pending ? snap.userCode : undefined;
  const verificationUri = onNode ? codexVerificationUrl : snap?.verificationUri === codexVerificationUrl
    ? snap.verificationUri : null;
  const statusText = onNode ? (nodeCode ? "等待运行节点确认登录，请保持此页面打开。" : "正在运行节点上获取 Codex 设备码…")
    : !snap ? null
    : pending ? `等待确认${Number.isFinite(expiry) ? `（代码有效至 ${new Date(expiry).toLocaleTimeString()}）` : "…"}`
    : snap.status === "success" ? "已确认登录，可以开始对话。"
    : snap.code === "auth_failed" ? describeAcpDeviceAttemptError(snap.error)
    : loginFailure(snap).message;

  return (
    <div className="space-y-2 px-1">
      {userCode ? (
        <p className="text-xs text-muted-foreground">
          {verificationUri ? <>
            打开{" "}<a href={verificationUri} target="_blank" rel="noreferrer" className="underline">{verificationUri}</a>，
          </> : null}
          输入代码 <span className="select-all font-mono text-foreground">{userCode}</span>
        </p>
      ) : null}
      {statusText ? <p className="text-xs text-muted-foreground" role="status">{statusText}</p> : null}
      {error ? <p className="text-xs text-muted-foreground" role="alert">{error}</p> : null}
      <div className="flex flex-wrap gap-2">
        {onNode ? <Button type="button" variant="ghost" size="sm" onClick={() => request.current?.abort()}>取消登录</Button>
        : pending ? <>
          {error ? <Button type="button" variant="outline" size="sm" disabled={!!busy} onClick={() => setError(null)}>重试查询</Button> : null}
          <Button type="button" variant="ghost" size="sm" disabled={!!busy} onClick={() => void cancel()}>
            {busy === "cancel" ? "正在取消…" : "取消登录"}
          </Button>
        </> : !quarantined ? (
          <>
          {snap?.code === "codex_server_region_unsupported" || error === "Codex device authentication operation failed" ? (
            <Button type="button" variant="outline" size="sm" disabled={!!busy || disabled} onClick={() => void start(true, true)}>在运行节点登录</Button>
          ) : null}
          <Button type="button" variant="outline" size="sm" disabled={!!busy || disabled} onClick={() => void start()}>
            {busy === "start" ? "正在获取设备码…" : busy === "load" ? "正在检查登录状态…" : "登录"}
          </Button>
          <Button type="button" variant="ghost" size="sm" disabled={!!busy || disabled} onClick={() => void start(true)}>
            重新授权或切换账号
          </Button>
          </>
        ) : null}
      </div>
    </div>
  );
}
