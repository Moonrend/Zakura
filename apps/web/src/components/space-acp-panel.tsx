"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { ChevronRight, Download, Loader2, Plus, RefreshCw, Terminal, Trash2 } from "lucide-react";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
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
  saveAcpConfig,
  fetchAcpDeviceLogin,
  startAcpDeviceLogin,
  pollAcpDeviceLogin,
  cancelAcpDeviceLogin,
  fetchAcpAuthRecovery,
  acknowledgeAcpAuthRecovery,
  type AcpAuthRecovery,
  probeAcpAdapter,
  installAcpAdapter,
  fetchAcpAdapterInstalls,
  fetchAcpAdapterStatus,
  type AcpAdapterInstallProgress,
  type AcpSettingsTarget,
  type AcpAdapterStatus,
  type AcpDeviceAttempt,
} from "@/lib/acp";
import { classifyAcpAuthError, describeAcpAuthError, describeAcpDeviceAttemptError } from "@/lib/acp-auth-errors";
import { WorkspaceTerminalDialog } from "@/components/workspace-terminal-dialog";
import type { AcpAgentConfig, AcpAgentSetup, AcpManagedField, AcpPublicProfile, AcpSetupMode } from "@zakura/shared";
import {
  acpManualSetupCommand,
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
  const [customId, setCustomId] = useState("");
  const [customDialogOpen, setCustomDialogOpen] = useState(false);
  const [terminalOpen, setTerminalOpen] = useState(false);
  const [terminalProfile, setTerminalProfile] = useState<string>();
  const [terminalProfileId, setTerminalProfileId] = useState<string>();
  const configRef = useRef<AcpAgentConfig | null>(null);
  const [adapterStatuses, setAdapterStatuses] = useState<AcpAdapterStatus[]>([]);
  const [installJobs, setInstallJobs] = useState<Record<string, AcpAdapterInstallProgress>>({});
  const requestedInstallsRef = useRef(new Set<string>());
  const notifiedInstallsRef = useRef(new Set<string>());
  const [installOutput, setInstallOutput] = useState<string | null>(null);
  const [probeResults, setProbeResults] = useState<Record<string, { installed: boolean; output: string }>>({});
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
      toast.error(message);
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
    const poll = async () => {
      try {
        const installs = await fetchAcpAdapterInstalls({ spaceId: id });
        if (!stopped && Array.isArray(installs)) {
          setInstallJobs((current) => {
            const next = Object.fromEntries(installs.map((job) => [job.profileId, job]));
            // Keep the immediate local feedback until the POST that creates the
            // server-side job returns. Otherwise this poll can win the race and
            // make a rebuild click look like it did nothing.
            for (const [profileId, job] of Object.entries(current)) {
              if (!next[profileId] && job.message.startsWith("正在提交")) {
                next[profileId] = job;
              }
            }
            return next;
          });
        }
      } catch {
        // A transient poll failure must not turn a healthy background pull into
        // a user-visible install failure. The next tick will retry.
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
        setInstallOutput(job.output ?? "镜像拉取及安装完成");
      } else {
        toast.error(job.error ?? job.message ?? "适配器安装失败");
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
    setTerminalProfile(profile.displayName || profile.id);
    setTerminalProfileId(profile.id);
    setTerminalOpen(true);
  }

  async function handleProbe(profileId: string) {
    try {
      const result = await probeAcpAdapter({ spaceId: id }, profileId);
      setProbeResults((prev) => ({ ...prev, [profileId]: result }));
      if (result.installed) {
        toast.success(`${profileId} 已就绪`);
      } else {
        toast.info(`${profileId} 未安装`);
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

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
      toast.success(job.state === "queued" ? "已加入镜像拉取队列" : "正在拉取镜像");
    } catch (err) {
      setInstallJobs((current) => {
        if (current[profileId]?.startedAt !== optimisticStartedAt) return current;
        const next = { ...current };
        delete next[profileId];
        return next;
      });
      const msg = err instanceof Error ? err.message : String(err);
      setInstallOutput(msg);
      toast.error(msg);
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
      toast.error(err instanceof Error ? err.message : String(err));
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
      (a) => a.profileId === profileId || a.id === profileId,
    );
    const probe = probeResults[profileId];
    return { status, probe };
  }

  if (!config) {
    if (loadError) {
      return (
        <div className="space-y-4">
          <div className="flex items-center justify-between gap-4 rounded-lg border bg-card p-4">
            <p className="min-w-0 flex-1 truncate text-sm text-muted-foreground">{loadError}</p>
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
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-xs text-muted-foreground">
          配置在工作区内运行的第三方编码 Agent（如 Claude Code、Codex）。
        </p>
        <SettingsSaveIndicator status={status} error={error} />
      </div>
      <ConfigErrorBanner error={configError} />

      <SettingsSection title="对话">
        <SettingsRow
          label="默认执行方"
          description="新对话默认使用"
        >
          <Select
            value={config.defaultRuntime || ZAKURA_RUNTIME_ID}
            onValueChange={(v) => {
              if (!v) return;
              patch((p) => ({ ...p, defaultRuntime: v }), true);
            }}
            items={[{ value: ZAKURA_RUNTIME_ID, label: "Zakura" }, ...enabledOptions]}
          >
            <SelectTrigger className="w-48">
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
      </SettingsSection>

      <SettingsSection
        title="ACP 代理"
        description="更新检查每 6 小时自动刷新，点击卡片可配置模型来源与登录凭据。"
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
              onClick={() => setCustomDialogOpen(true)}
            >
              <Plus className="size-3.5" />
              添加自定义命令
            </Button>
          </div>
        }
      >
        <div className="grid gap-2.5 sm:grid-cols-2">
          {catalog.map((profile) => {
            const setup = config.agents[profile.id] ?? defaultSetupForProfile(profile);
            const row = rowState(profile, setup);
            const { status: adapterStatus, probe } = getAdapterInstallInfo(profile.id);
            const installJob = installJobs[profile.id];
            const isInstalling =
              installJob?.state === "queued" || installJob?.state === "pulling";
            const isInstalled = probe?.installed || (adapterStatus?.installed?.length ?? 0) > 0;
            const hasUpdate = adapterStatus?.updateAvailable;
            const isContainer = adapterStatus?.source === "container";
            const imageMissing = isContainer && adapterStatus?.imageReady === false;
            const needsPrepare = imageMissing && !isInstalling;
            const canRebuild = isContainer && !imageMissing && !isInstalling;

            const statusParts: string[] = [];
            if (isInstalling) {
              statusParts.push(installJob.state === "queued" ? "排队中" : "拉取中");
            } else if (isContainer) {
              statusParts.push(
                imageMissing
                  ? "镜像待拉取"
                  : `容器${adapterStatus?.latest ? ` v${adapterStatus.latest}` : ""}`,
              );
            } else if (isInstalled) {
              statusParts.push(
                `已安装${adapterStatus?.installed?.[0] ? ` v${adapterStatus.installed[0]}` : ""}`,
              );
            }
            if (hasUpdate && !isContainer && adapterStatus?.latest) {
              statusParts.push(`可更新至 ${adapterStatus.latest}`);
            }
            if (row === "on_needs_config") {
              statusParts.push("待配置");
            } else if (row === "off_configured") {
              statusParts.push("已关闭");
            }

            return (
              <div
                key={profile.id}
                className="relative flex flex-wrap items-center gap-3 rounded-xl bg-surface-2/60 p-3.5 ring-1 ring-border/65 transition-colors hover:bg-surface-2"
              >
                <button
                  type="button"
                  className="absolute inset-0 rounded-xl focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  aria-label={profile.displayName}
                  onClick={() => setSelectedId(profile.id)}
                />
                <span className="pointer-events-none flex size-9 shrink-0 items-center justify-center rounded-lg bg-muted text-sm font-medium text-foreground">
                  {(profile.displayName || profile.id).slice(0, 1).toUpperCase()}
                </span>
                <span className="pointer-events-none min-w-0 flex-1">
                  <span className="block truncate text-sm font-medium">
                    {profile.displayName || profile.id}
                  </span>
                  {profile.description ? (
                    <span className="mt-0.5 block truncate text-xs text-muted-foreground">
                      {profile.description}
                    </span>
                  ) : null}
                  {statusParts.length > 0 ? (
                    <span
                      className={cn(
                        "mt-0.5 block truncate text-[11px] text-muted-foreground",
                        row === "on_needs_config" && "text-warning",
                      )}
                    >
                      {statusParts.join(" · ")}
                    </span>
                  ) : null}
                </span>
                <div className="relative z-10 flex shrink-0 items-center gap-2">
                  {setup.enabled && !isContainer && (hasUpdate || !isInstalled) && !isInstalling ? (
                    <Button
                      type="button"
                      variant={hasUpdate ? "default" : "outline"}
                      size="sm"
                      className="h-7 text-xs"
                      onClick={(e) => {
                        e.stopPropagation();
                        void handleInstall(profile.id, Boolean(hasUpdate));
                      }}
                    >
                      {hasUpdate ? <RefreshCw className="size-3" /> : <Download className="size-3" />}
                      {hasUpdate ? "更新" : "安装"}
                    </Button>
                  ) : null}
                  {setup.enabled && needsPrepare ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="h-7 text-xs"
                      onClick={(e) => {
                        e.stopPropagation();
                        void handleInstall(profile.id, false);
                      }}
                    >
                      <Download className="size-3" />
                      拉取镜像
                    </Button>
                  ) : null}
                  {setup.enabled && canRebuild ? (
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      className="h-7 text-xs"
                      onClick={(e) => {
                        e.stopPropagation();
                        void handleInstall(profile.id, false, true);
                      }}
                    >
                      <RefreshCw className="size-3" />
                      重建
                    </Button>
                  ) : null}
                  {isInstalling ? (
                    <Loader2 className="size-3.5 animate-spin text-muted-foreground" />
                  ) : null}
                  <ChevronRight className="pointer-events-none size-4 text-muted-foreground/60" />
                  <Switch
                    checked={setup.enabled}
                    aria-label={`启用 ${profile.displayName}`}
                    onCheckedChange={(enabled) => {
                      const nextSetup: AcpAgentSetup =
                        enabled && shouldDefaultToZakuraRoute(profile, setup)
                          ? { ...setup, enabled, modelProvider: "zakura" }
                          : { ...setup, enabled };
                      upsert(nextSetup, true);
                      if (enabled && missingRequiredAcpField(profile, nextSetup)) {
                        setSelectedId(profile.id);
                      }
                    }}
                  />
                </div>
                {installJob &&
                (installJob.state === "queued" ||
                  installJob.state === "pulling" ||
                  installJob.state === "failed") ? (
                  <div className="relative z-10 w-full pl-12">
                    <ProgressLinear
                      value={installJob.percent ?? undefined}
                      indeterminate={
                        installJob.state !== "failed" && installJob.percent == null
                      }
                      barClassName={installJob.state === "failed" ? "bg-destructive" : undefined}
                    />
                    <p
                      className={cn(
                        "mt-1 truncate text-[11px] text-muted-foreground",
                        installJob.state === "failed" && "text-destructive",
                      )}
                      title={installJob.error || installJob.message}
                    >
                      {installJob.state === "failed"
                        ? installJob.error || installJob.message
                        : `${installJob.message}${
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
      </SettingsSection>

      <Sheet
        open={Boolean(selectedProfile)}
        onOpenChange={(open) => {
          if (!open) setSelectedId(null);
        }}
      >
        <SheetContent className="flex w-full flex-col gap-0 overflow-y-auto p-0 sm:max-w-xl">
          <SheetHeader className="sticky top-0 z-10 shrink-0 border-b border-border/60 bg-popover px-5 py-4 pr-12">
            <div className="flex items-center justify-between gap-2">
              <SheetTitle className="truncate">
                {selectedProfile?.displayName || selectedProfile?.id || "ACP 代理"}
              </SheetTitle>
              <SettingsSaveIndicator status={status} error={error} />
            </div>
            <SheetDescription className={selectedProfile?.description ? "text-xs" : "sr-only"}>
              {selectedProfile?.description || "配置 ACP Agent 的模型路由、登录凭据与启动参数"}
            </SheetDescription>
          </SheetHeader>

          {selectedProfile ? (
            <>
              <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-4">
                <p className="text-xs leading-relaxed text-muted-foreground">
                  适配器镜像按需拉取（首次启动自动安装），可在卡片上执行安装或更新。
                </p>

                <div className="divide-y divide-border/60">
                  <SettingsRow
                    label="启用代理"
                    description="在新建对话的执行方列表中展示"
                  >
                    <Switch
                      checked={selectedSetup.enabled}
                      aria-label={`启用 ${selectedProfile.displayName}`}
                      onCheckedChange={(enabled) => {
                        const nextSetup: AcpAgentSetup =
                          enabled && shouldDefaultToZakuraRoute(selectedProfile, selectedSetup)
                            ? { ...selectedSetup, enabled, modelProvider: "zakura" }
                            : { ...selectedSetup, enabled };
                        upsert(nextSetup, true);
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
                      <SelectTrigger className="w-44">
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
                      description="留空使用默认路由"
                    >
                      <Input
                        className="max-w-72 font-mono"
                        placeholder="留空使用默认路由"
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
                            if (v === "self") openTerminal(selectedProfile);
                          }
                        }}
                        items={setupModeItems(selectedProfile.setupModes)}
                      >
                        <SelectTrigger className="w-44">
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
                          value={selectedSetup.command ?? ""}
                          onChange={(e) => upsert({ ...selectedSetup, command: e.target.value })}
                        />
                      </SettingsRow>
                      <SettingsRow label="参数" description="空格分隔；含空格的参数用引号包裹">
                        <Input
                          className="max-w-72 font-mono"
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
                    {selectedProfile.id === "claude-code" ? (
                      <>
                        <p className="text-xs text-muted-foreground">
                          在本机运行 <span className="font-mono">claude setup-token</span>{" "}
                          后将 token 粘贴到下方。若订阅 token 被拒绝，请改用 API Key。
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
                    {selectedProfile.id === "codex" ? (
                      <CodexDevicePanel
                        key={`${id}:${authRecoveryVersion}`}
                        agentId={{ spaceId: id }}
                      />
                    ) : null}
                    {selectedProfile.id !== "claude-code" &&
                    selectedProfile.id !== "codex" &&
                    manualCommand ? (
                      <div className="flex items-center justify-between gap-4 rounded-xl bg-surface-2/60 p-3.5 ring-1 ring-border/65">
                        <p className="min-w-0 text-xs text-muted-foreground">
                          在容器内运行{" "}
                          <span className="font-mono text-foreground">{manualCommand.display}</span>{" "}
                          完成登录；对话遇到认证请求时也会弹出协议登录。
                        </p>
                        <Button
                          type="button"
                          variant="outline"
                          size="sm"
                          className="shrink-0"
                          onClick={() => openTerminal(selectedProfile)}
                        >
                          <Terminal className="size-3.5" />
                          进入容器登录
                        </Button>
                      </div>
                    ) : null}
                    {selectedProfile.id === "claude-code" ? (
                      <p className="text-xs text-muted-foreground">
                        也可在对话中通过 ACP 协议完成登录。
                      </p>
                    ) : selectedProfile.id === "codex" ? (
                      <p className="text-xs text-muted-foreground">
                        也可在对话界面直接通过设备码完成登录。
                      </p>
                    ) : null}
                  </div>
                ) : null}

                {modelProvider !== "zakura" &&
                selectedSetup.setupMode === "self" &&
                manualCommand ? (
                  <div className="flex items-center justify-between gap-4 rounded-xl bg-surface-2/60 p-3.5 ring-1 ring-border/65">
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
                      进入容器内配置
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

              {!selectedProfile.managed ? (
                <SheetFooter className="mt-auto shrink-0 flex-row items-center justify-between border-t border-border/60 px-5 py-3.5">
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                    onClick={() => {
                      void (async () => {
                        const ok = await confirm({
                          title: `删除自定义 Agent「${selectedProfile.displayName}」？`,
                          description: "已保存的命令与凭证会一并移除。",
                          confirmLabel: "删除",
                          destructive: true,
                        });
                        if (!ok) return;
                        patch((prev) => {
                          const agents = { ...prev.agents };
                          delete agents[selectedProfile.id];
                          return { ...prev, agents };
                        }, true);
                        setSelectedId(null);
                      })();
                    }}
                  >
                    <Trash2 className="size-3.5" />
                    删除
                  </Button>
                </SheetFooter>
              ) : null}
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
        <DialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>安装日志</DialogTitle>
            <DialogDescription className="sr-only">
              ACP 适配器镜像拉取与安装输出
            </DialogDescription>
          </DialogHeader>
          <pre className="max-h-[60vh] overflow-auto rounded-xl bg-surface-2 p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap">
            {installOutput}
          </pre>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setInstallOutput(null)}>
              关闭
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={customDialogOpen} onOpenChange={setCustomDialogOpen}>
        <DialogContent className="sm:max-w-md">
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
              if (config.agents[nextId] || catalog.some((p) => p.id === nextId)) {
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
            <div className="space-y-1.5">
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
        ticketPath={terminalProfileId ? `/api/spaces/${encodeURIComponent(id)}/acp/agents/${encodeURIComponent(terminalProfileId)}/terminal-ticket` : undefined}
        request={terminalProfileId ? { profileId: terminalProfileId, profileName: terminalProfile } : undefined}
        open={terminalOpen}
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
        Agent 配置文件解析失败（{error}），下方显示的是空配置。原数据可能仍在；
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
        type={field.type === "password" ? "password" : "text"}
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

function shouldDefaultToZakuraRoute(
  profile: AcpPublicProfile,
  setup: AcpAgentSetup,
): boolean {
  if (!supportsAcpZakuraRoute(profile)) return false;
  if (setup.command?.trim()) return false;
  if (setup.modelProvider === "zakura") return false;
  if (setup.setupMode !== "api_key") return false;
  return (
    !setup.managed.api_key?.trim() &&
    !setup.managed.base_url?.trim() &&
    !setup.managed.oauth_token?.trim()
  );
}

function rowState(
  profile: AcpPublicProfile,
  setup: AcpAgentSetup,
): "off_empty" | "off_configured" | "on_needs_config" | "on_ready" {
  const hasCredentials = Object.values(setup.managed).some((v) => v.trim() !== "");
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

export function CodexDevicePanel({
  agentId,
  onCompleted,
}: {
  agentId: AcpSettingsTarget;
  onCompleted?: () => void;
}) {
  // Parent settings renders a fresh target object on every render. Key by its
  // identity so polling is stable, and switching Spaces unmounts all old work.
  const targetKey = typeof agentId === "string" ? `agent:${agentId}` : `space:${agentId.spaceId}`;
  return <CodexDeviceAttemptPanel key={targetKey} targetKey={targetKey} onCompleted={onCompleted} />;
}

function CodexDeviceAttemptPanel({
  targetKey,
  onCompleted,
}: {
  targetKey: string;
  onCompleted?: () => void;
}) {
  const [snap, setSnap] = useState<AcpDeviceAttempt | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState<"load" | "start" | "cancel" | null>(null);
  const generation = useRef(0);
  const request = useRef<AbortController | null>(null);
  const mounted = useRef(false);
  const onCompletedRef = useRef(onCompleted);
  onCompletedRef.current = onCompleted;
  const target = useCallback((): AcpSettingsTarget => targetKey.startsWith("space:")
    ? { spaceId: targetKey.slice(6) }
    : targetKey.slice(6), [targetKey]);

  useEffect(() => {
    mounted.current = true;
    const current = ++generation.current;
    const controller = new AbortController();
    request.current = controller;
    setBusy("load");
    void fetchAcpDeviceLogin(target(), "codex", controller.signal)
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
  }, [target]);

  useEffect(() => {
    if (!snap || snap.status !== "pending" || error || busy) return;
    const attemptId = snap.attemptId;
    const current = generation.current;
    const controller = new AbortController();
    const interval = Number.isFinite(snap.interval) && snap.interval > 0 ? snap.interval : 5;
    const nextPoll = snap.nextPollAt ? Date.parse(snap.nextPollAt) : NaN;
    const delay = Number.isFinite(nextPoll)
      ? Math.max(1000, nextPoll - Date.now())
      : Math.max(1, interval) * 1000;
    const timer = window.setTimeout(() => {
      request.current = controller;
      void pollAcpDeviceLogin(target(), "codex", attemptId, controller.signal)
        .then((next) => {
          if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
          if (next.attemptId !== attemptId) throw new Error("设备登录尝试不匹配，请重试查询");
          setSnap((previous) => previous?.attemptId === attemptId ? next : previous);
          if (next.status === "complete") {
            onCompletedRef.current?.();
          }
        })
        .catch((err) => {
          if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
          const failure = classifyAcpAuthError(err);
          const expiresAt = Date.parse(snap.expiresAt);
          // The server polls in the background too; a concurrent poll returns a
          // version conflict and a dropped request may still finish server-side.
          // Neither is a failure: re-read later, until the code's own expiry.
          if ((failure.kind === "conflict" || failure.kind === "timeout")
            && (!Number.isFinite(expiresAt) || Date.now() < expiresAt + 60_000)) {
            setSnap((previous) => previous?.attemptId === attemptId
              ? { ...previous, nextPollAt: new Date(Date.now() + interval * 1000).toISOString() }
              : previous);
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
  }, [snap, error, busy, target]);

  const start = async () => {
    if (busy || request.current) return;
    const current = ++generation.current;
    const controller = new AbortController();
    request.current = controller;
    setBusy("start");
    setError(null);
    try {
      const next = await startAcpDeviceLogin(target(), "codex", controller.signal);
      if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
      setSnap(next);
    } catch (err) {
      if (mounted.current && !controller.signal.aborted && generation.current === current) {
        const existing = await fetchAcpDeviceLogin(target(), "codex", controller.signal).catch(() => null);
        if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
        if (existing && (existing.status === "pending" || existing.status === "unknown")) {
          setSnap(existing);
          setError(null);
        } else {
          setError(describeAcpAuthError(err));
        }
      }
    } finally {
      if (request.current === controller) request.current = null;
      if (mounted.current && generation.current === current) setBusy(null);
    }
  };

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
      const result = await cancelAcpDeviceLogin(target(), "codex", attemptId, controller.signal);
      if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
      if (!result.cancelled) throw new Error("服务端尚未确认取消");
      // The attempt may have completed before cancel reached the server. The
      // acknowledgement alone is not proof that cancellation beat persistence.
      const confirmed = await pollAcpDeviceLogin(target(), "codex", attemptId, controller.signal);
      if (!mounted.current || controller.signal.aborted || generation.current !== current) return;
      if (confirmed.attemptId !== attemptId || confirmed.status === "pending") {
        throw new Error("服务端尚未确认取消");
      }
      setSnap((previous) => previous?.attemptId === attemptId ? confirmed : previous);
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
  const unknown = snap?.status === "unknown";
  const expiry = snap ? Date.parse(snap.expiresAt) : NaN;
  const verificationUri = snap?.verificationUri === "https://auth.openai.com/codex/device"
    ? snap.verificationUri : null;
  const statusText = !snap ? null
    : unknown ? "凭据写入结果未知。请管理员确认操作已停止，并恢复此配置的认证状态后再登录；不要直接重试登录。"
    : pending ? `等待确认${Number.isFinite(expiry) ? `（代码有效至 ${new Date(expiry).toLocaleTimeString()}）` : "…"}`
    : snap.status === "complete" ? "已安全写入 Space 工作区 auth.json"
    : snap.status === "cancelled" ? "设备登录已取消"
    : snap.status === "expired" ? "设备码已过期，请重新开始"
    : describeAcpDeviceAttemptError(snap.error);

  return (
    <div className="space-y-2 px-1">
      {pending && snap.userCode ? (
        <p className="text-xs text-muted-foreground">
          {verificationUri ? <>
            打开{" "}<a href={verificationUri} target="_blank" rel="noreferrer" className="underline">{verificationUri}</a>，
          </> : null}
          输入代码 <span className="font-mono text-foreground">{snap.userCode}</span>
        </p>
      ) : null}
      {statusText ? <p className="text-xs text-muted-foreground" role="status">{statusText}</p> : null}
      {error ? <p className="text-xs text-muted-foreground" role="alert">{error}</p> : null}
      <div className="flex flex-wrap gap-2">
        {pending ? <>
          {error ? <Button type="button" variant="outline" size="sm" disabled={!!busy} onClick={() => setError(null)}>重试查询</Button> : null}
          <Button type="button" variant="ghost" size="sm" disabled={!!busy} onClick={() => void cancel()}>
            {busy === "cancel" ? "正在取消…" : "取消登录"}
          </Button>
        </> : !unknown ? (
          <Button type="button" variant="outline" size="sm" disabled={!!busy} onClick={() => void start()}>
            {busy === "start" ? "正在获取设备码…" : busy === "load" ? "正在检查登录状态…" : snap ? "重新开始设备登录" : "开始设备码登录"}
          </Button>
        ) : null}
      </div>
    </div>
  );
}
