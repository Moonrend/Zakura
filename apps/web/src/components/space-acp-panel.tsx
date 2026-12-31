"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { RuntimeIcon } from "@/components/chat/runtime-icon";

import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import Link from "next/link";
import { usePathname, useRouter, useSearchParams } from "next/navigation";
import { toast } from "sonner";
import { ExternalLink, MoreHorizontal, Plus, SquareTerminal } from "lucide-react";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  EmptyState,
  ListGroup,
  ListRow,
  PageHeader,
  PageShell,
  SettingsLoadError,
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
  switchLabelHidden,
} from "@/components/settings-shell";
import { useAutoSave } from "@/hooks/use-auto-save";
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { MenuItem } from "@/components/ui/menu-item";
import { PageLoading } from "@/components/ui/progress-linear";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Tooltip } from "@/components/ui/tooltip";
import type { IconComponent } from "@/lib/icon-context";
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
  fetchAcpAgentMeta,
  fetchAcpAccountStatus,
  logoutAcpAccount,
  adoptMyAcpLogin,
  type AcpAccountStatus,
  type AcpAgentChangeRecord,
  type AcpAgentMeta,
} from "@/lib/acp";
import { fetchAgents } from "@/lib/agents";
import { classifyAcpAuthError, describeAcpAuthError, type AcpAuthFailure } from "@/lib/acp-auth-errors";
import { useMeOptional } from "@/components/me-context";
import { usePermissions } from "@/hooks/use-permissions";
import { expiredLogin, loginFailure, loginPollDelay } from "@/lib/acp-login";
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

/** 登录方式：三种 setupMode，加上走 Zakura 模型路由（modelProvider = zakura）。 */
type SignInMethod = AcpSetupMode | "route";

type AddChoice =
  | { kind: "agent"; profile: AcpPublicProfile; method: SignInMethod; name: string }
  | { kind: "custom"; id: string };

function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  const index = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const value = bytes / 1024 ** index;
  return `${value >= 100 || index === 0 ? value.toFixed(0) : value.toFixed(1)} ${units[index]}`;
}

function installActive(job: AcpAdapterInstallProgress | undefined): boolean {
  return job?.state === "queued" || job?.state === "pulling";
}

function mergeInstallJobs(
  current: Record<string, AcpAdapterInstallProgress>,
  installs: AcpAdapterInstallProgress[],
): Record<string, AcpAdapterInstallProgress> {
  const next = Object.fromEntries(installs.map((job) => [job.profileId, job]));
  // Keep the immediate local feedback until the POST that creates the
  // server-side job returns. Otherwise a read can win the race and make a
  // rebuild click look like it did nothing.
  for (const [profileId, job] of Object.entries(current)) {
    const incoming = next[profileId];
    if (job.message.startsWith("正在提交") || !incoming ||
        Date.parse(incoming.startedAt) < Date.parse(job.startedAt) ||
        (incoming.startedAt === job.startedAt && (job.state === "completed" || job.state === "failed"))) {
      next[profileId] = job;
    }
  }
  return next;
}

export function SpaceAcpPanel({ spaceId }: { spaceId: string }) {
  const id = spaceId;
  const router = useRouter();
  const pathname = usePathname();
  const searchParams = useSearchParams();
  const selectedId = searchParams.get("agent");
  const { confirm } = useConfirmDialog();
  const [config, setConfig] = useState<AcpAgentConfig | null>(null);
  const [profiles, setProfiles] = useState<AcpPublicProfile[]>([]);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [configError, setConfigError] = useState<string | null>(null);
  const [addOpen, setAddOpen] = useState(false);
  const [addKey, setAddKey] = useState(0);
  const [creating, setCreating] = useState(false);
  const [guideId, setGuideId] = useState<string | null>(null);
  const [deviceLoginId, setDeviceLoginId] = useState<string | null>(null);
  const [terminalOpen, setTerminalOpen] = useState(false);
  const loginWindow = useTerminalLoginWindow(terminalOpen);
  const [terminalProfile, setTerminalProfile] = useState<string>();
  const [terminalProfileId, setTerminalProfileId] = useState<string>();
  const configRef = useRef<AcpAgentConfig | null>(null);
  const [adapterStatuses, setAdapterStatuses] = useState<AcpAdapterStatus[]>([]);
  const [installJobs, setInstallJobs] = useState<Record<string, AcpAdapterInstallProgress>>({});
  const requestedInstallsRef = useRef(new Set<string>());
  const notifiedInstallsRef = useRef(new Set<string>());
  const registryRefreshedRef = useRef(false);
  const [logAdapterId, setLogAdapterId] = useState<string | null>(null);
  const [authRecoveryVersion, setAuthRecoveryVersion] = useState(0);
  const [agentMeta, setAgentMeta] = useState<Record<string, AcpAgentMeta>>({});
  const [agentNames, setAgentNames] = useState<Record<string, string>>({});
  // Space subscription logins, one status read per agent unless an action refreshes it.
  const [accounts, setAccounts] = useState<Record<string, AcpAccountStatus>>({});
  // A failed account action keeps its retry, so 重试 repeats exactly what failed.
  const [accountErrors, setAccountErrors] = useState<Record<string, { failure: AcpAuthFailure; retry: () => void } | null>>({});
  const [advancedOpen, setAdvancedOpen] = useState("");
  const [accountBusy, setAccountBusy] = useState<Record<string, "logout" | "adopt">>({});
  const requestedAccountsRef = useRef(new Set<string>());
  const nameDirtyRef = useRef(false);
  /** Edits held only in local state (names, secrets being typed) that no save has picked up yet. */
  const localDirtyRef = useRef(false);
  const deletedRef = useRef(new Set<string>());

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

  const { status, error, schedule, saveNow, flush } = useAutoSave(persist);
  const statusRef = useRef(status);
  statusRef.current = status;

  /** Save everything not yet saved: the debounced patch and local-only edits. */
  const flushEdits = useCallback(() => {
    const current = configRef.current;
    if (localDirtyRef.current && current) {
      localDirtyRef.current = false;
      nameDirtyRef.current = false;
      saveNow(current);
    } else {
      flush();
    }
  }, [flush, saveNow]);

  // Leaving a detail (back link, browser Back) or the page must not drop edits
  // still waiting for their debounce or blur.
  useEffect(() => () => flushEdits(), [selectedId, flushEdits]);

  /**
   * `keepLocal` is for refreshes after a sign-in: while edits are unsaved or a
   * save is in flight, the server copy is older than the screen, so only the
   * adapter state is refreshed and the edits are saved instead.
   */
  const load = useCallback(async (options?: { keepLocal?: boolean }): Promise<AcpAdapterStatus[] | null> => {
    setLoadError(null);
    try {
      const [res, adapters, installs, meta] = await Promise.all([
        fetchAcpConfig({ spaceId: id }),
        fetchAcpAdapterStatus({ spaceId: id }).catch(() => []),
        fetchAcpAdapterInstalls({ spaceId: id }).catch(() => []),
        fetchAcpAgentMeta(id).catch(() => null),
      ]);
      if (meta) setAgentMeta(meta);
      const unsaved = localDirtyRef.current || statusRef.current === "dirty" || statusRef.current === "saving";
      if (options?.keepLocal && unsaved && configRef.current) {
        flushEdits();
      } else {
        configRef.current = res.config;
        setConfig(res.config);
        setProfiles(Array.isArray(res.profiles) ? res.profiles : []);
        setConfigError(res.configError ?? null);
      }
      const statuses = Array.isArray(adapters) ? adapters : [];
      setAdapterStatuses(statuses);
      const safeInstalls = Array.isArray(installs) ? installs : [];
      setInstallJobs((current) => mergeInstallJobs(current, safeInstalls));
      if (!registryRefreshedRef.current) {
        registryRefreshedRef.current = true;
        // The plain status is served from a 6h-TTL registry cache, so a newly
        // published version would stay invisible for hours. Re-read it once.
        void fetchAcpAdapterStatus({ spaceId: id }, { refresh: true })
          .then((next) => { if (Array.isArray(next)) setAdapterStatuses(next); })
          .catch(() => undefined);
      }
      return statuses;
    } catch (err) {
      setLoadError(err instanceof Error ? err.message : String(err));
      return null;
    }
  }, [id, flushEdits]);

  useEffect(() => {
    void load();
  }, [load]);

  const hasActiveInstall = Object.values(installJobs).some(installActive);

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
          setInstallJobs((current) => mergeInstallJobs(current, installs));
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
        toast.success("镜像已就绪");
      } else {
        toast.error(safeConnectionText(job.error ?? job.message ?? "镜像准备失败"));
      }
      void fetchAcpAdapterStatus({ spaceId: id }).then(setAdapterStatuses).catch(() => undefined);
    }
  }, [id, installJobs]);

  function commit(next: AcpAgentConfig, immediate = false) {
    // Every save sends the whole config, local-only edits included.
    localDirtyRef.current = false;
    configRef.current = next;
    setConfig(next);
    if (immediate) saveNow(next);
    else schedule(next);
  }

  /** 敏感字段编辑只改本地状态：每个按键都触发防抖保存会把没输完的 key 存库。 */
  function commitLocal(next: AcpAgentConfig) {
    localDirtyRef.current = true;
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

  function saveLocalEdits() {
    const current = configRef.current;
    if (!current) return;
    localDirtyRef.current = false;
    saveNow(current);
  }

  function openTerminal(profile: AcpPublicProfile) {
    const setup = acpManualSetupCommand(profile.id);
    loginWindow.prepare(setup.command[1] === "login" || acpAdapterId(profile.id) === "claude-code");
    setTerminalProfile(profile.displayName || profile.id);
    setTerminalProfileId(profile.id);
    setTerminalOpen(true);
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

  function imageReady(adapter: string): boolean {
    const job = installJobs[adapter];
    return Boolean(
      getAdapterInstallInfo(adapter).status?.imageReady ||
      (job?.state === "completed" && requestedInstallsRef.current.has(`${adapter}:${job.startedAt}`)),
    );
  }

  function profileFor(profileId: string): AcpPublicProfile {
    const known = profiles.find((p) => p.id === profileId);
    if (known) return known;
    const setup = configRef.current?.agents[profileId]
      ?? parseAcpAgentSetup(profileId, { enabled: false, setupMode: "api_key" });
    return publicProfileForSetup(setup);
  }

  // Right after creation, open the sign-in the instance needs: the device code
  // for Codex, the terminal for CLIs with a login command. Waits for the image,
  // since the terminal runs inside the adapter container.
  useEffect(() => {
    if (!guideId || !config || selectedId !== guideId) return;
    const profile = profiles.find((p) => p.id === guideId);
    const setup = config.agents[guideId];
    if (!profile || !setup || !setup.enabled) return;
    const adapter = acpAdapterId(guideId);
    if (profile.managed && !imageReady(adapter)) return;
    const account = accounts[guideId];
    if (usesSpaceAccount(setup) && !account) return;
    setGuideId(null);
    if (setup.modelProvider !== "native" || setup.setupMode === "api_key") return;
    // Only a manager signs the Space in, and only when it isn't already.
    if (account && (!account.canManage || account.state === "authenticated")) return;
    if (adapter === "codex") {
      if (setup.setupMode === "oauth") setDeviceLoginId(guideId);
      return;
    }
    if (adapter !== "claude-code" && acpManualSetupCommand(adapter).command[0] !== "bash") {
      openTerminal(profile);
    }
    // openTerminal and imageReady read the latest state through this render.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [config, guideId, profiles, selectedId, adapterStatuses, installJobs, accounts]);

  const refreshAccount = useCallback(async (profileId: string) => {
    requestedAccountsRef.current.add(profileId);
    try {
      const next = await fetchAcpAccountStatus(id, profileId);
      setAccounts((current) => ({ ...current, [profileId]: next }));
    } catch {
      // The server still enforces who may sign in; an unreadable status keeps
      // the controls so a manager is never locked out by a failed read.
      setAccounts((current) => ({ ...current, [profileId]: { state: "unknown", canManage: true, personalLoginAvailable: false } }));
    }
  }, [id]);

  useEffect(() => {
    if (!config) return;
    for (const setup of Object.values(config.agents)) {
      if (usesSpaceAccount(setup) && !requestedAccountsRef.current.has(setup.id)) void refreshAccount(setup.id);
    }
  }, [config, refreshAccount]);

  async function runAccountAction(profileId: string, kind: "logout" | "adopt", action: () => Promise<unknown>) {
    setAccountBusy((current) => ({ ...current, [profileId]: kind }));
    setAccountErrors((current) => ({ ...current, [profileId]: null }));
    try {
      await action();
    } catch (err) {
      const retry = () => void runAccountAction(profileId, kind, action);
      setAccountErrors((current) => ({ ...current, [profileId]: { failure: classifyAcpAuthError(err), retry } }));
    } finally {
      await refreshAccount(profileId);
      setAccountBusy((current) => {
        const next = { ...current };
        delete next[profileId];
        return next;
      });
    }
  }

  async function logoutSpaceAccount(profileId: string, name: string) {
    const ok = await confirm({
      title: `退出 ${name}？`,
      description: "退出后，空间里所有人都要等管理员重新登录才能使用这个 Agent。",
      confirmLabel: "退出",
      destructive: true,
    });
    if (ok) await runAccountAction(profileId, "logout", () => logoutAcpAccount(id, profileId));
  }

  async function adoptMine(profileId: string, replace: boolean) {
    if (replace) {
      const ok = await confirm({
        title: "改用你已登录的账号？",
        description: "空间里所有成员都会改用你的账号使用这个 Agent，当前的空间账号会被替换。",
        confirmLabel: "改用",
      });
      if (!ok) return;
    }
    await runAccountAction(profileId, "adopt", () => adoptMyAcpLogin(id, profileId, replace));
  }

  // Name the Agents behind 「由 Agent 创建」 marks. Only fetched when there are any.
  useEffect(() => {
    const wanted = Object.values(agentMeta)
      .flatMap((meta) => [meta.createdBy?.agentId, meta.updatedBy?.agentId])
      .filter((agentId): agentId is string => Boolean(agentId) && !(agentId! in agentNames));
    if (!wanted.length) return;
    let cancelled = false;
    void fetchAgents()
      .then((agents) => {
        if (cancelled) return;
        const names: Record<string, string> = {};
        for (const agent of agents) names[agent.id] = agent.name;
        // Unknown ids (deleted Agents) stay as "Agent" without asking again.
        for (const agentId of wanted) names[agentId] ??= "";
        setAgentNames((current) => ({ ...current, ...names }));
      })
      .catch(() => undefined);
    return () => { cancelled = true; };
  }, [agentMeta, agentNames]);

  // `?agent=` for an instance that no longer exists: go back to the list.
  useEffect(() => {
    if (!config || !selectedId || config.agents[selectedId]) return;
    router.replace(pathname);
    if (!deletedRef.current.has(selectedId)) toast.info("没有找到这个代理，它可能已被删除。");
  }, [config, selectedId, pathname, router]);

  async function handleInstall(profileId: string, isUpdate = false, isRebuild = false) {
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
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      // The request never created a job. Show the failure where the progress
      // was, with the same retry and log actions as a failed pull.
      setInstallJobs((current) => {
        if (current[profileId]?.startedAt !== optimisticStartedAt) return current;
        const now = new Date().toISOString();
        return {
          ...current,
          [profileId]: { ...current[profileId], state: "failed", message: msg, error: msg, updatedAt: now, finishedAt: now },
        };
      });
      toast.error(safeConnectionText(msg));
    }
  }

  function setEnabled(profileId: string, enabled: boolean) {
    const setup = configRef.current?.agents[profileId];
    if (!setup) return;
    // A stopped agent can't start new chats, so it can't stay their default.
    patch((prev) => ({
      ...prev,
      agents: { ...prev.agents, [profileId]: { ...setup, enabled } },
      defaultRuntime: !enabled && prev.defaultRuntime === profileId ? ZAKURA_RUNTIME_ID : prev.defaultRuntime,
    }), true);
    const adapter = acpAdapterId(profileId);
    if (enabled && profileFor(profileId).managed && !imageReady(adapter) && !installActive(installJobs[adapter])) {
      void handleInstall(adapter);
    }
  }

  const detailHref = (profileId: string) => `${pathname}?agent=${encodeURIComponent(profileId)}`;

  async function deleteInstance(profileId: string, name: string) {
    const ok = await confirm({
      title: `删除「${name}」？`,
      description: "已有对话将不能再使用它。聊天记录和镜像会保留；以后还要用的话，可以改为停用。",
      confirmLabel: "删除",
      destructive: true,
    });
    if (!ok) return;
    deletedRef.current.add(profileId);
    if (deviceLoginId === profileId) setDeviceLoginId(null);
    patch((prev) => {
      const agents = { ...prev.agents };
      delete agents[profileId];
      return { ...prev, agents, defaultRuntime: prev.defaultRuntime === profileId ? ZAKURA_RUNTIME_ID : prev.defaultRuntime };
    }, true);
    setGuideId(null);
    if (selectedId === profileId) router.push(pathname);
  }

  async function createAgent(choice: AddChoice): Promise<string | null> {
    if (creating) return null;
    if (choice.kind === "custom") {
      upsert(
        {
          id: choice.id,
          enabled: true,
          setupMode: "self",
          displayName: choice.id,
          command: choice.id,
          args: [],
          managed: {},
        },
        true,
      );
      setAddOpen(false);
      router.push(detailHref(choice.id));
      return null;
    }
    setCreating(true);
    try {
      const adapter = choice.profile.id;
      const routed = choice.method === "route";
      const instance = await addAcpInstance(
        id,
        adapter,
        choice.method === "route" ? "api_key" : choice.method,
        routed,
        getAdapterInstallInfo(adapter).status?.pinnedVersion,
        choice.name,
      );
      const statuses = await load();
      setAddOpen(false);
      // The instance exists on the server now. If the reload failed, the list
      // shows the load error with 重试 instead of a detail it can't render.
      if (!statuses) return null;
      const ready = statuses.find((a) => a.profileId === acpAdapterId(adapter))?.imageReady;
      if (!ready && !installActive(installJobs[adapter])) void handleInstall(adapter);
      setGuideId(instance);
      router.push(detailHref(instance));
      return null;
    } catch (err) {
      return safeConnectionText(err instanceof Error ? err.message : String(err));
    } finally {
      setCreating(false);
    }
  }

  const saveIndicator = status === "idle" ? null : (
    <>
      <SettingsSaveIndicator status={status} error={error && safeConnectionText(error)} />
      {status === "error" ? (
        <Button variant="secondary" size="compact" onClick={saveLocalEdits}>重试</Button>
      ) : null}
    </>
  );

  if (!config) {
    return (
      <PageShell width="narrow">
        <PageHeader title="ACP 代理" />
        {loadError
          ? <SettingsLoadError label="ACP 代理" error={safeConnectionText(loadError)} onRetry={() => void load()} />
          : <PageLoading />}
      </PageShell>
    );
  }

  const catalog = profiles.length
    ? profiles
    : Object.values(config.agents).map((s) => publicProfileForSetup(s));
  const adapters = catalog.filter((p) => p.managed && p.id === acpAdapterId(p.id))
    .map((p) => lookupBuiltinAcpProfile(p.id) ?? p);
  const instances = Object.values(config.agents).map((setup) => {
    const profile = catalog.find((p) => p.id === setup.id) ?? publicProfileForSetup(setup);
    return { setup, profile, name: setup.displayName || profile.displayName || setup.id };
  });

  const defaultRuntime = config.defaultRuntime || ZAKURA_RUNTIME_ID;
  const enabledOptions = instances
    .filter(({ setup }) => setup.enabled || setup.id === defaultRuntime)
    .map(({ setup, name }) => ({ value: setup.id, label: setup.enabled ? name : `${name}（已停用）` }));
  if (defaultRuntime !== ZAKURA_RUNTIME_ID && !config.agents[defaultRuntime]) {
    // A default saved before its agent was removed elsewhere. Name it instead of showing a raw id.
    enabledOptions.push({ value: defaultRuntime, label: "已删除的代理" });
  }

  const logJob = logAdapterId ? installJobs[logAdapterId] : undefined;

  const notices = (
    <>
      {loadError ? (
        <SettingsLoadError label="ACP 代理" error={`刷新失败：${safeConnectionText(loadError)}`} onRetry={() => void load()} />
      ) : null}
      <ConfigErrorBanner error={configError} onReload={() => void load()} />
    </>
  );

  const dialogs = (
    <>
      <AddAgentDialog
        key={addKey}
        open={addOpen}
        onOpenChange={(open) => { if (!creating) setAddOpen(open); }}
        adapters={adapters}
        takenNames={instances.map((item) => item.name)}
        isTaken={(customId) => Boolean(config.agents[customId]) || acpAdapterId(customId) !== customId || catalog.some((p) => p.id === customId)}
        creating={creating}
        blocked={status === "dirty" || status === "saving"}
        onSubmit={createAgent}
      />

      <Dialog open={Boolean(logJob)} onOpenChange={(open) => { if (!open) setLogAdapterId(null); }}>
        <DialogContent size="lg">
          <DialogHeader>
            <DialogTitle>镜像日志</DialogTitle>
            <DialogDescription>最近一次准备镜像的输出。</DialogDescription>
          </DialogHeader>
          <pre className="max-h-[60dvh] overflow-auto rounded-[4px] border border-border p-3 font-mono text-caption whitespace-pre-wrap wrap-anywhere">
            {safeConnectionText(logJob?.output || logJob?.error || logJob?.message || "")}
          </pre>
          <DialogFooter>
            <Button variant="secondary" onClick={() => setLogAdapterId(null)}>关闭</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <WorkspaceTerminalDialog
        loginWindow={loginWindow}
        ticketPath={terminalProfileId ? `/api/spaces/${encodeURIComponent(id)}/acp/agents/${encodeURIComponent(terminalProfileId)}/terminal-ticket` : undefined}
        request={terminalProfileId ? { profileId: terminalProfileId, profileName: terminalProfile } : undefined}
        open={terminalOpen}
        onExit={code => { if (code === 0) { setTerminalOpen(false); toast.success("登录配置已保存"); void load({ keepLocal: true }); if (terminalProfileId) void refreshAccount(terminalProfileId); } }}
        onOpenChange={setTerminalOpen}
        describeError={describeAcpAuthError}
      />
    </>
  );

  /** One line of image state, or null when nothing needs saying. */
  function imageState(adapter: string): { text: string; failed?: boolean; busy?: boolean } | null {
    const job = installJobs[adapter];
    const adapterStatus = getAdapterInstallInfo(adapter).status;
    if (installActive(job)) {
      return { text: job!.percent != null ? `正在准备镜像 ${Math.round(job!.percent)}%` : "正在准备镜像", busy: true };
    }
    if (job?.state === "failed") return { text: "镜像准备失败", failed: true };
    if (adapterStatus?.updateAvailable) return { text: "有新版本" };
    if (!imageReady(adapter)) return { text: "镜像未就绪" };
    return null;
  }

  const selected = selectedId ? instances.find((item) => item.setup.id === selectedId) : undefined;

  // An unknown `?agent=` renders the list while the effect above replaces the URL.
  if (selected) {
    const { setup, profile, name } = selected;
    const adapter = acpAdapterId(setup.id);
    const registry = acpAgentByProfile(adapter);
    const methods = signInMethods(profile);
    const supportsZakura = supportsAcpZakuraRoute(profile);
    const method: SignInMethod = supportsZakura && setup.modelProvider === "zakura" ? "route" : setup.setupMode;
    const flowStep = registry?.ui?.flows.find((flow) => flow.mode === method)?.steps[0];
    const manualCommand = acpManualSetupCommand(setup.id);
    const terminalCommand = manualCommand.command[0] === "bash" ? null : manualCommand.display;
    const job = installJobs[adapter];
    const adapterStatus = getAdapterInstallInfo(adapter).status;
    const ready = imageReady(adapter);
    const token = setup.managed.oauth_token?.trim();
    // Account sign-in runs inside the adapter container, so it waits for the
    // image. Keys and other fields can be filled in meanwhile.
    const awaitingImage = profile.managed && !ready;
    const opensByItself = guideId === setup.id && adapter !== "claude-code"
      && (adapter === "codex" ? method === "oauth" : Boolean(terminalCommand) && (method === "oauth" || method === "self"));
    const signInText = (normal: ReactNode): ReactNode => !awaitingImage ? normal
      : job?.state === "failed" ? "镜像准备失败。重试成功后才能登录。"
      : opensByItself ? "镜像准备好后会自动打开登录。"
      : "镜像准备好后才能登录。";

    const fieldRow = (field: AcpManagedField, description?: ReactNode) => (
      <ManagedFieldRow
        key={field.id}
        field={field}
        setup={setup}
        description={description}
        onSensitiveChange={(value) =>
          upsertLocal({ ...setup, managed: { ...setup.managed, [field.id]: value } })
        }
        onSensitiveCommit={saveLocalEdits}
        onChange={(value) =>
          upsert({ ...setup, managed: { ...setup.managed, [field.id]: value } })
        }
      />
    );

    const keyFields = profile.managedFields.filter((field) => field.id !== "oauth_token");
    const primaryFields = keyFields.filter((field) => field.required || field.type === "password" || field.sensitive);
    const optionalFields = keyFields.filter((field) => !primaryFields.includes(field));
    const tokenField = profile.managedFields.find((field) => field.id === "oauth_token");

    const terminalButton = (label: string) => (
      <Button variant="secondary" size="compact" leadingIcon={SquareTerminal} disabled={awaitingImage} onClick={() => openTerminal(profile)}>
        {label}
      </Button>
    );

    const openRecovery = () => {
      setDeviceLoginId(null);
      setAdvancedOpen("advanced");
      window.requestAnimationFrame(() => document.getElementById("acp-advanced")?.scrollIntoView({ block: "start" }));
    };

    let signInRows: ReactNode = null;
    if (method === "route") {
      signInRows = (
        <SettingsRow label="模型" description="沿用空间的模型授权，留空使用默认路由。" htmlFor="acp-route-model">
          <Input
            id="acp-route-model"
            className="w-60 max-w-full font-mono"
            placeholder="默认路由"
            value={setup.managed.model ?? ""}
            onChange={(e) => upsert({ ...setup, managed: { ...setup.managed, model: e.target.value } })}
          />
        </SettingsRow>
      );
    } else if (method === "api_key") {
      signInRows = primaryFields.length ? primaryFields.map((field) => fieldRow(field)) : null;
    } else if (method === "oauth") {
      const account = accounts[setup.id];
      const canManage = account?.canManage ?? false;
      const busy = accountBusy[setup.id];
      const error = accountErrors[setup.id];
      const startLogin = () => (adapter === "codex" ? setDeviceLoginId(setup.id) : openTerminal(profile));
      const loginHint: ReactNode = adapter === "codex"
        ? sentence(flowStep) ?? "用设备码在 OpenAI 授权页登录。"
        : adapter === "claude-code"
          ? "在终端中授权 Claude 账号。"
          : terminalCommand
            ? <>
                {sentence(flowStep) ?? <>在终端运行 <code className="font-mono">{terminalCommand}</code> 完成授权。</>}
                {adapter === "pi" || adapter === "gemini-cli" ? "授权后输入 /quit 退出，登录才会保存。" : null}
              </>
            : "在终端中按代理的提示完成登录。";
      const loginButton = adapter === "codex"
        ? (
            <Button variant="secondary" size="compact" aria-haspopup="dialog" disabled={awaitingImage || Boolean(busy)} onClick={startLogin}>
              登录
            </Button>
          )
        : terminalButton(terminalCommand || adapter === "claude-code" ? "登录" : "打开终端");
      const label = account?.state === "authenticated"
        ? `空间账号：${account.accountLabel ?? "已登录"}`
        : account?.state === "unauthenticated" ? "未登录" : "空间账号";
      let description: ReactNode;
      if (adapter === "claude-code" && token) description = "正在使用高级设置中填写的订阅令牌，所有成员共用。";
      else if (!account) description = "正在检查登录状态…";
      else if (!canManage) description = "由有「管理 Agent」权限的成员登录，所有成员共用。";
      else if (account.state === "authenticated") description = "所有成员共用这个账号。";
      else if (account.state === "unknown") description = signInText(<>暂时无法确认登录状态。{loginHint}</>);
      else description = signInText(loginHint);
      let controls: ReactNode = null;
      if (account && canManage && !(adapter === "claude-code" && token)) {
        controls = account.state === "authenticated" ? (
          <>
            <Button variant="secondary" size="compact" loading={busy === "logout"} disabled={Boolean(busy)} onClick={() => void logoutSpaceAccount(setup.id, name)}>
              退出
            </Button>
            <RowMenu
              name={name}
              items={[
                { label: "重新登录", onSelect: startLogin },
                ...(account.personalLoginAvailable ? [{ label: "改用我已登录的账号", onSelect: () => void adoptMine(setup.id, true) }] : []),
              ]}
            />
          </>
        ) : (
          <>
            {account.personalLoginAvailable && account.state === "unauthenticated" ? (
              <Button variant="ghost" size="compact" loading={busy === "adopt"} disabled={Boolean(busy)} onClick={() => void adoptMine(setup.id, false)}>
                使用我已登录的账号
              </Button>
            ) : null}
            {loginButton}
          </>
        );
      }
      signInRows = (
        <SettingsRow
          label={label}
          description={
            <>
              {description}
              {error ? (
                <AcpAuthFailureNote
                  failure={error.failure}
                  onRetry={error.retry}
                  onReconnect={startLogin}
                  onDeviceLogin={startLogin}
                  onRecover={openRecovery}
                />
              ) : null}
            </>
          }
        >
          {controls}
        </SettingsRow>
      );
    } else if (method === "self") {
      const canManage = accounts[setup.id]?.canManage ?? false;
      signInRows = (
        <SettingsRow
          label="终端配置"
          description={
            <>
              {signInText(
                terminalCommand
                  ? <>凭据保存在工作区卷中，配置一次即可。终端会运行 <code className="font-mono">{terminalCommand}</code>。</>
                  : "凭据保存在工作区卷中，配置一次即可。",
              )}
              <span className="mt-0.5 block">终端里的配置由所有成员共用，需要「管理 Agent」权限才能打开配置终端。</span>
            </>
          }
        >
          {canManage ? terminalButton("打开终端") : null}
        </SettingsRow>
      );
    }

    let imageRow: ReactNode = null;
    if (profile.managed) {
      let description: ReactNode;
      let action: ReactNode = null;
      if (installActive(job)) {
        description = `正在准备${job!.percent != null ? ` ${Math.round(job!.percent)}%` : "…"}${
          job!.totalBytes > 0 ? `（${formatBytes(job!.downloadedBytes)} / ${formatBytes(job!.totalBytes)}）` : ""
        }`;
      } else if (job?.state === "failed") {
        description = <span className="text-destructive">{safeConnectionText(job.error || job.message)}</span>;
        action = (
          <>
            <Button variant="ghost" size="compact" aria-haspopup="dialog" onClick={() => setLogAdapterId(adapter)}>查看日志</Button>
            <Button variant="secondary" size="compact" onClick={() => void handleInstall(adapter)}>重试</Button>
          </>
        );
      } else if (adapterStatus?.updateAvailable) {
        description = adapterStatus.latest ? `有新版本 ${adapterStatus.latest}。` : "有新版本。";
        action = <Button variant="secondary" size="compact" onClick={() => void handleInstall(adapter, true)}>更新</Button>;
      } else if (ready) {
        description = "已就绪。";
      } else {
        description = "尚未下载。";
        action = <Button variant="secondary" size="compact" onClick={() => void handleInstall(adapter)}>下载</Button>;
      }
      imageRow = (
        <SettingsRow label="镜像" description={<span role="status" className="tabular-nums">{description}</span>}>
          {action}
        </SettingsRow>
      );
    }

    return (
      <PageShell width="narrow">
        <PageHeader
          title={name}
          description={
            agentChangeLine(agentMeta[setup.id], agentNames) ? (
              <>
                {agentMeta[setup.id]?.description || profile.description}
                <span className="mt-0.5 block text-caption">{agentChangeLine(agentMeta[setup.id], agentNames)}</span>
              </>
            ) : agentMeta[setup.id]?.description || profile.description || undefined
          }
          back={{ href: pathname, label: "ACP 代理" }}
          actions={saveIndicator}
        />
        {notices}

        <SettingsSection title="基本">
          <SettingsRow label="显示名称" description="空间成员在新对话中看到的名字。留空使用自动名称。" htmlFor="acp-display-name">
            <Input
              id="acp-display-name"
              className="w-60 max-w-full"
              maxLength={80}
              placeholder={profile.displayName}
              value={setup.displayName ?? ""}
              onChange={(e) => {
                nameDirtyRef.current = true;
                upsertLocal({ ...setup, displayName: e.target.value });
              }}
              onBlur={() => {
                if (!nameDirtyRef.current) return;
                nameDirtyRef.current = false;
                saveLocalEdits();
              }}
              onKeyDown={(e) => {
                if (e.key === "Enter") e.currentTarget.blur();
              }}
            />
          </SettingsRow>
          <SettingsRow label="启用" description="停用后不会出现在新对话中，已有对话不受影响。">
            <Switch
              label={`启用 ${name}`}
              className={switchLabelHidden}
              checked={setup.enabled}
              onToggle={() => setEnabled(setup.id, !setup.enabled)}
            />
          </SettingsRow>
          {imageRow}
        </SettingsSection>

        <SettingsSection title="登录">
          {!methods.some((item) => item.value === method) && methods[0] ? (
            // The registry can withdraw a sign-in method (for example an API key)
            // from an agent. Keep the instance running as saved until switched.
            <SettingsRow
              label="登录方式"
              description={`此代理已不再提供「${methodLabel(profile, method)}」登录。切换前仍按原设置启动，请改用「${methods[0].label}」重新登录。`}
            >
              <Button
                variant="secondary"
                size="compact"
                onClick={() => {
                  const next = methods[0]!.value;
                  upsert(next === "route" ? { ...setup, modelProvider: "zakura" } : { ...setup, modelProvider: "native", setupMode: next }, true);
                }}
              >
                改用{methods[0].label}
              </Button>
            </SettingsRow>
          ) : methods.length > 1 ? (
            <SettingsRow label="登录方式" description={method === "route" ? "用空间的模型路由运行，覆盖代理自身的模型设置。" : undefined}>
              <Select
                value={method}
                onValueChange={(value) => {
                  const next = methods.find((item) => item.value === value)?.value;
                  if (!next || next === method) return;
                  upsert(
                    next === "route"
                      ? { ...setup, modelProvider: "zakura" }
                      : { ...setup, modelProvider: "native", setupMode: next },
                    true,
                  );
                }}
              >
                <SelectTrigger aria-label="登录方式" className="w-56" />
                <SelectContent>
                  {methods.map((item, index) => (
                    <SelectItem key={item.value} index={index} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </SettingsRow>
          ) : (
            <SettingsRow label="登录方式">
              <span className="text-body text-muted-foreground">{methods[0]?.label ?? methodLabel(profile, method)}</span>
            </SettingsRow>
          )}
          {signInRows}
        </SettingsSection>

        <Accordion
          id="acp-advanced"
          className="-mx-3 w-auto max-w-none scroll-mt-20"
          value={advancedOpen}
          onValueChange={(value: string) => setAdvancedOpen(value)}
        >
          <AccordionItem value="advanced" highlight="trigger">
            <AccordionTrigger>高级</AccordionTrigger>
            <AccordionContent>
              <div className="min-w-0 rounded-xl border border-border bg-card px-4 text-foreground wrap-anywhere [&>*:not(:first-child)]:border-t [&>*:not(:first-child)]:border-border">
                {!profile.managed ? (
                  <>
                    <SettingsRow label="命令" description="在工作区内执行的命令。" htmlFor="acp-command">
                      <Input
                        id="acp-command"
                        className="w-60 max-w-full font-mono"
                        value={setup.command ?? ""}
                        onChange={(e) => upsert({ ...setup, command: e.target.value })}
                      />
                    </SettingsRow>
                    <SettingsRow label="参数" description="用空格分隔，含空格的参数用引号包裹。" htmlFor="acp-args">
                      <Input
                        id="acp-args"
                        className="w-60 max-w-full font-mono"
                        type={safeConnectionText((setup.args ?? []).join(" ")) === (setup.args ?? []).join(" ") ? "text" : "password"}
                        value={(setup.args ?? [])
                          .map((a) => (/\s/.test(a) ? `"${a}"` : a))
                          .join(" ")}
                        onChange={(e) => upsert({ ...setup, args: splitShellArgs(e.target.value) })}
                      />
                    </SettingsRow>
                  </>
                ) : null}
                {method === "api_key" ? optionalFields.map((field) => fieldRow(field)) : null}
                {method === "oauth" && adapter === "claude-code" && tokenField
                  ? fieldRow(tokenField, <>在本机运行 <code className="font-mono">claude setup-token</code> 后粘贴。填写后优先使用。</>)
                  : null}
                {profile.managed && ready && !installActive(job) ? (
                  <SettingsRow label="重新下载镜像" description="镜像损坏或启动异常时使用。">
                    <Button variant="secondary" size="compact" onClick={() => void handleInstall(adapter, false, true)}>
                      重新下载
                    </Button>
                  </SettingsRow>
                ) : null}
                <AcpAuthRecoveryPanel
                  key={`${id}:${setup.id}`}
                  spaceId={id}
                  profileId={setup.id}
                  onReconciled={() => setAuthRecoveryVersion((version) => version + 1)}
                />
              </div>
            </AccordionContent>
          </AccordionItem>
        </Accordion>

        <SettingsSection>
          <SettingsRow label="删除代理" description="聊天记录和镜像会保留。">
            <Button variant="destructive" size="compact" onClick={() => void deleteInstance(setup.id, name)}>
              删除
            </Button>
          </SettingsRow>
        </SettingsSection>

        {adapter === "codex" && method === "oauth" ? (
          <CodexDevicePanel
            key={`${id}:${setup.id}:${authRecoveryVersion}`}
            profileId={setup.id}
            agentId={{ spaceId: id }}
            onLoginSaved={() => { void load({ keepLocal: true }); void refreshAccount(setup.id); }}
            onRecover={openRecovery}
            dialog={{
              open: deviceLoginId === setup.id,
              onOpenChange: (open) => setDeviceLoginId(open ? setup.id : null),
              title: `登录 ${name}`,
            }}
          />
        ) : null}
        {dialogs}
      </PageShell>
    );
  }

  return (
    <PageShell width="narrow">
      <PageHeader
        title="ACP 代理"
        description="在空间的工作区里运行 Claude Code、Codex、Gemini CLI 等代理。"
        actions={
          <>
            {saveIndicator}
            <Button
              leadingIcon={Plus}
              aria-haspopup="dialog"
              disabled={creating}
              onClick={() => { setAddKey((key) => key + 1); setAddOpen(true); }}
            >
              添加
            </Button>
          </>
        }
      />
      {notices}

      <SettingsSection>
        <SettingsRow label="新对话默认执行方" description="新建对话时默认使用的代理。">
          <Select
            value={defaultRuntime}
            onValueChange={(v) => {
              if (!v) return;
              patch((p) => ({ ...p, defaultRuntime: v }), true);
            }}
          >
            <SelectTrigger aria-label="新对话默认执行方" className="w-56" />
            <SelectContent>
              <SelectItem index={0} value={ZAKURA_RUNTIME_ID}>Zakura</SelectItem>
              {enabledOptions.map((item, index) => (
                <SelectItem key={item.value} index={index + 1} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </SettingsRow>
      </SettingsSection>

      <SettingsSection plain>
        {instances.length ? (
          <ListGroup aria-label="ACP 代理">
            {instances.map(({ setup, profile, name }) => {
              const adapter = acpAdapterId(setup.id);
              const image = profile.managed ? imageState(adapter) : null;
              const needsConfig = setup.enabled && rowState(profile, setup) === "on_needs_config";
              const meta = image?.busy || image?.failed
                ? <span className={image.failed ? "text-destructive" : "tabular-nums"}>{image.text}</span>
                : needsConfig ? "需要配置"
                : setup.enabled && usesSpaceAccount(setup) && accounts[setup.id]?.state === "unauthenticated" ? "未登录"
                : image ? image.text
                : defaultRuntime === setup.id ? "默认"
                : null;
              const updateAvailable = profile.managed && !installActive(installJobs[adapter]) && Boolean(getAdapterInstallInfo(adapter).status?.updateAvailable);
              const failed = profile.managed && installJobs[adapter]?.state === "failed";
              return (
                <ListRow
                  key={setup.id}
                  href={detailHref(setup.id)}
                  leading={<RuntimeIcon id={setup.id} className="size-4" />}
                  title={agentMeta[setup.id]?.createdBy ? (
                    <>
                      {name}
                      <span className="ml-2 text-caption font-normal text-muted-foreground">由 Agent 创建</span>
                    </>
                  ) : name}
                  description={methodLabel(profile, supportsAcpZakuraRoute(profile) && setup.modelProvider === "zakura" ? "route" : setup.setupMode)}
                  meta={meta}
                  actions={
                    <>
                      <Switch
                        label={`启用 ${name}`}
                        className={switchLabelHidden}
                        checked={setup.enabled}
                        onToggle={() => setEnabled(setup.id, !setup.enabled)}
                      />
                      <RowMenu
                        name={name}
                        items={[
                          ...(updateAvailable ? [{ label: "更新", onSelect: () => void handleInstall(adapter, true) }] : []),
                          ...(failed ? [
                            { label: "重试准备镜像", onSelect: () => void handleInstall(adapter) },
                            { label: "查看日志", onSelect: () => setLogAdapterId(adapter) },
                          ] : []),
                          { label: "删除", destructive: true, onSelect: () => void deleteInstance(setup.id, name) },
                        ]}
                      />
                    </>
                  }
                />
              );
            })}
          </ListGroup>
        ) : (
          <div className="rounded-xl border border-border bg-card">
            <EmptyState
              title="还没有代理"
              description="添加一个代理后，就能在新对话中选择它。"
              action={
                <Button
                  variant="secondary"
                  size="compact"
                  leadingIcon={Plus}
                  aria-haspopup="dialog"
                  onClick={() => { setAddKey((key) => key + 1); setAddOpen(true); }}
                >
                  添加代理
                </Button>
              }
            />
          </div>
        )}
      </SettingsSection>
      {dialogs}
    </PageShell>
  );
}

function formatChangeTime(at: string): string {
  const date = new Date(at);
  return Number.isNaN(date.getTime())
    ? at
    : date.toLocaleString("zh-CN", { month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit" });
}

/** One line saying which Agent created or last changed this config, and when. */
function agentChangeLine(meta: AcpAgentMeta | undefined, names: Record<string, string>): string | null {
  const describe = (record: AcpAgentChangeRecord, verb: string) => {
    const agent = names[record.agentId] ? `Agent「${names[record.agentId]}」` : "Agent";
    return `由 ${agent} 在 ${formatChangeTime(record.at)} ${verb}`;
  };
  if (meta?.updatedBy) return describe(meta.updatedBy, "修改");
  if (meta?.createdBy) return describe(meta.createdBy, "创建");
  return null;
}

/** Subscription logins and terminal configuration are the Space's: one home per Space and agent. */
function usesSpaceAccount(setup: AcpAgentSetup): boolean {
  return (setup.setupMode === "oauth" || setup.setupMode === "self") && setup.modelProvider !== "zakura";
}

function sentence(text: string | undefined): string | undefined {
  if (!text) return undefined;
  return /[。.！？]$/.test(text) ? text : `${text}。`;
}

/** 登录方式的名称。API Key 沿用注册表的叫法（GitHub PAT、个人令牌等）。 */
function methodLabel(profile: AcpPublicProfile, method: SignInMethod): string {
  if (method === "route") return "Zakura 路由";
  if (method === "oauth") return "账号登录";
  if (method === "self") return "终端配置";
  return acpAgentByProfile(profile.id)?.ui?.flows.find((flow) => flow.mode === "api_key")?.label || "API Key";
}

/** 代理支持的登录方式，注册表推荐的排在最前。 */
function signInMethods(profile: AcpPublicProfile): { value: SignInMethod; label: string }[] {
  const primary = acpAgentByProfile(profile.id)?.ui?.primary;
  const order: SignInMethod[] = ["oauth", "api_key", "route", "self"];
  const available = order.filter((method) =>
    method === "route" ? supportsAcpZakuraRoute(profile) : profile.setupModes.includes(method),
  );
  if (primary && available.includes(primary)) {
    available.splice(available.indexOf(primary), 1);
    available.unshift(primary);
  }
  return available.map((value) => ({ value, label: methodLabel(profile, value) }));
}

function defaultSignInMethod(profile: AcpPublicProfile): SignInMethod {
  return signInMethods(profile)[0]?.value ?? "api_key";
}

function suggestName(base: string, taken: string[]): string {
  const used = new Set(taken);
  if (!used.has(base)) return base;
  let n = 2;
  while (used.has(`${base} ${n}`)) n += 1;
  return `${base} ${n}`;
}

const CUSTOM_AGENT = "__custom__";
const agentIcons = new Map<string, IconComponent>();

function agentIcon(agentId: string): IconComponent {
  let icon = agentIcons.get(agentId);
  if (!icon) {
    const Icon = ({ className }: { className?: string }) =>
      agentId === CUSTOM_AGENT
        ? <SquareTerminal aria-hidden className={className ?? "size-4"} />
        : <RuntimeIcon id={agentId} className={className ?? "size-4"} />;
    icon = Icon;
    agentIcons.set(agentId, icon);
  }
  return icon;
}

function AddAgentDialog({
  open,
  onOpenChange,
  adapters,
  takenNames,
  isTaken,
  creating,
  blocked,
  onSubmit,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  adapters: AcpPublicProfile[];
  takenNames: string[];
  isTaken: (id: string) => boolean;
  creating: boolean;
  blocked: boolean;
  onSubmit: (choice: AddChoice) => Promise<string | null>;
}) {
  const [agent, setAgent] = useState("");
  const [name, setName] = useState("");
  const [method, setMethod] = useState<SignInMethod>("api_key");
  const [customId, setCustomId] = useState("");
  const [nameEdited, setNameEdited] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const items = [
    ...adapters.map((p) => ({ value: p.id, label: p.displayName || p.id })),
    { value: CUSTOM_AGENT, label: "自定义命令" },
  ];
  const profile = adapters.find((p) => p.id === agent);
  const methods = profile ? signInMethods(profile) : [];
  const custom = agent === CUSTOM_AGENT;

  function pick(value: string) {
    setAgent(value);
    setError(null);
    const next = adapters.find((p) => p.id === value);
    if (next) {
      if (!nameEdited) setName(suggestName(next.displayName || next.id, takenNames));
      setMethod(defaultSignInMethod(next));
    }
  }

  async function submit() {
    if (creating) return;
    setError(null);
    if (custom) {
      const nextId = customId.trim().toLowerCase();
      if (!/^[a-z0-9][a-z0-9._-]{0,47}$/.test(nextId)) {
        setError("只能使用小写字母、数字、点、下划线和连字符，以字母或数字开头。");
        return;
      }
      if (isTaken(nextId)) {
        setError("这个标识已被使用。");
        return;
      }
      setError(await onSubmit({ kind: "custom", id: nextId }));
      return;
    }
    if (!profile) return;
    setError(await onSubmit({ kind: "agent", profile, method, name }));
  }

  const canSubmit = !blocked && (custom ? Boolean(customId.trim()) : Boolean(profile));

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="sm">
        <DialogHeader>
          <DialogTitle>添加代理</DialogTitle>
          <DialogDescription>镜像会在添加后自动下载。</DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (canSubmit) void submit();
          }}
        >
          <Field>
            <FieldLabel htmlFor="acp-add-agent">代理</FieldLabel>
            <Combobox items={items} value={agent} onValueChange={pick}>
              <ComboboxInput id="acp-add-agent" placeholder="搜索代理" autoFocus />
              <ComboboxContent>
                <ComboboxEmpty>没有匹配的代理</ComboboxEmpty>
                <ComboboxList>
                  {(item) => {
                    const value = typeof item === "string" ? item : item.value;
                    const label = typeof item === "string" ? item : item.label;
                    return (
                      <ComboboxItem key={value} value={value} icon={agentIcon(value)}>
                        {label}
                      </ComboboxItem>
                    );
                  }}
                </ComboboxList>
              </ComboboxContent>
            </Combobox>
          </Field>

          {custom ? (
            <Field>
              <FieldLabel htmlFor="acp-add-command">命令</FieldLabel>
              <Input
                id="acp-add-command"
                className="font-mono"
                placeholder="my-cli"
                value={customId}
                onChange={(e) => { setCustomId(e.target.value); setError(null); }}
              />
              <FieldDescription>工作区里可执行的命令，也用作它的标识。</FieldDescription>
            </Field>
          ) : profile ? (
            <>
              <Field>
                <FieldLabel htmlFor="acp-add-name">名称</FieldLabel>
                <Input
                  id="acp-add-name"
                  maxLength={80}
                  value={name}
                  onChange={(e) => { setName(e.target.value); setNameEdited(true); }}
                />
              </Field>
              {methods.length > 1 ? (
                <Field>
                  <FieldLabel htmlFor="acp-add-method">登录方式</FieldLabel>
                  <Select
                    value={method}
                    onValueChange={(value) => {
                      const next = methods.find((item) => item.value === value)?.value;
                      if (next) setMethod(next);
                    }}
                  >
                    <SelectTrigger id="acp-add-method" className="w-full" />
                    <SelectContent>
                      {methods.map((item, index) => (
                        <SelectItem key={item.value} index={index} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </Field>
              ) : null}
            </>
          ) : null}

          {error ? <FieldError>{error}</FieldError> : blocked ? (
            <p role="status" className="text-caption text-muted-foreground">正在保存刚才的更改，保存后即可添加。</p>
          ) : null}

          <DialogFooter className="mt-2">
            <Button type="button" variant="secondary" disabled={creating} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" loading={creating} disabled={!canSubmit}>
              添加
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function RowMenu({ name, items }: {
  name: string;
  items: { label: string; onSelect: () => void; destructive?: boolean }[];
}) {
  const [open, setOpen] = useState(false);
  return (
    <DropdownMenu size="compact" open={open} onOpenChange={setOpen}>
      {/* Closed while the menu is open, or the bubble reopens over it. */}
      <Tooltip content="更多操作" forceOpen={open ? false : undefined}>
        <DropdownTrigger
          render={
            <Button variant="ghost" size="icon-compact" aria-label={`${name} 的更多操作`}>
              <MoreHorizontal />
            </Button>
          }
        />
      </Tooltip>
      <DropdownContent align="end">
        {items.map((item, index) => (
          <MenuItem
            key={item.label}
            index={index}
            label={item.label}
            destructive={item.destructive}
            onSelect={item.onSelect}
          />
        ))}
      </DropdownContent>
    </DropdownMenu>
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
function ConfigErrorBanner({ error, onReload }: { error: string | null; onReload: () => void }) {
  if (!error) return null;
  return (
    <div role="alert" className="flex min-w-0 flex-wrap items-start justify-between gap-x-6 gap-y-2">
      <div className="min-w-0 flex-1 basis-64">
        <p className="text-body text-destructive wrap-anywhere">代理配置无法解析：{safeConnectionText(error)}</p>
        <p className="mt-0.5 text-caption text-muted-foreground">
          下面显示的是空配置，原数据可能仍在。修改任意设置并保存会重写为有效配置；如需找回原内容，请联系管理员检查数据库。
        </p>
      </div>
      <Button variant="secondary" size="compact" onClick={onReload}>重新加载</Button>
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
  description,
  onChange,
  onSensitiveChange,
  onSensitiveCommit,
}: {
  field: AcpManagedField;
  setup: AcpAgentSetup;
  description?: ReactNode;
  onChange: (value: string) => void;
  onSensitiveChange: (value: string) => void;
  onSensitiveCommit: () => void;
}) {
  const sensitive = field.type === "password" || field.sensitive === true;
  const value = setup.managed[field.id] ?? "";
  const inputId = `acp-field-${field.id}`;
  return (
    <SettingsRow
      label={field.required ? `${field.label}（必填）` : field.label}
      description={description ?? field.help}
      htmlFor={inputId}
    >
      <Input
        id={inputId}
        type={sensitive ? "password" : "text"}
        inputMode={field.type === "url" ? "url" : undefined}
        className="w-60 max-w-full"
        placeholder={field.placeholder}
        value={value}
        autoComplete="off"
        onChange={(e) => (sensitive ? onSensitiveChange(e.target.value) : onChange(e.target.value))}
        onBlur={() => {
          if (sensitive) onSensitiveCommit();
        }}
        onKeyDown={(e) => {
          if (sensitive && e.key === "Enter") e.currentTarget.blur();
        }}
      />
    </SettingsRow>
  );
}

function rowState(
  profile: AcpPublicProfile,
  setup: AcpAgentSetup,
): "off_empty" | "off_configured" | "on_needs_config" | "on_ready" {
  const hasCredentials = Object.entries(setup.managed).some(([key, value]) => !key.startsWith("home_") && value.trim() !== "");
  if (!setup.enabled) return hasCredentials ? "off_configured" : "off_empty";
  return missingRequiredAcpField(profile, setup) ? "on_needs_config" : "on_ready";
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
  const checkboxId = `acp-recovery-confirm-${profileId}`;
  return (
    <>
      <SettingsRow label="认证恢复" description="登录操作异常中断时，由空间 owner 或 admin 检查并解除认证隔离。">
        <Button variant="secondary" size="compact" loading={busy === "check"} disabled={!!busy} onClick={() => void check()}>
          {snapshot ? "重新检查" : "检查"}
        </Button>
      </SettingsRow>
      {authentication || snapshot || error ? (
        <div className="flex flex-col items-start gap-2 py-3 text-caption text-muted-foreground">
          {authentication ? (
            <>
              <p className="wrap-anywhere">
                进行中的认证操作：{authentication.kind}，原节点 {authentication.nodeId || "未知"}，电脑 {authentication.computerId || "未知"}。
              </p>
              <p>
                {expired ? "租约已到期，但不代表远端操作已经结束。" : "租约尚未到期或到期时间未知，暂不能恢复；到期后请重新检查。"}
                必须先确认原节点的旧登录、ACP 会话和凭据写入操作真实已结束。原节点离线或仍有 ACP / 登录容器时，服务端会拒绝恢复。
              </p>
              <p>恢复只解除认证隔离，保留现有凭据文件，不代表已成功登录；需要时请重新开始登录。</p>
              <div className="flex items-start gap-2">
                <Checkbox
                  id={checkboxId}
                  className="mt-0.5"
                  checked={confirmed}
                  disabled={!!busy || !expired || !snapshot?.recoveryToken}
                  onCheckedChange={(checked) => setConfirmed(Boolean(checked))}
                />
                <Label htmlFor={checkboxId} className="text-caption font-normal text-muted-foreground">
                  我已确认旧远端操作真实结束，并理解此操作不会删除凭据或完成登录。
                </Label>
              </div>
              <Button
                variant="secondary"
                size="compact"
                loading={busy === "recover"}
                disabled={!!busy || !expired || !confirmed || !snapshot?.recoveryToken}
                onClick={() => void recover()}
              >
                解除认证隔离
              </Button>
            </>
          ) : snapshot ? (
            <p role="status">
              {reconciled ? "已解除认证隔离，现有凭据未改动。尚未重新登录，请按需开始新的登录。" : "当前没有待恢复的认证操作；这不表示登录成功。"}
            </p>
          ) : null}
          {error ? <p role="alert" className="text-destructive">{error}</p> : null}
        </div>
      ) : null}
    </>
  );
}

/**
 * A login error as one sentence and its one action. Text the server didn't
 * phrase for people (an adapter's own message) only appears as a tooltip.
 */
function AcpAuthFailureNote({ failure, onRetry, onReconnect, onDeviceLogin, onRecover, hideRetry = false }: {
  failure: AcpAuthFailure;
  onRetry?: () => void;
  onReconnect?: () => void;
  onDeviceLogin?: () => void;
  onRecover?: () => void;
  /** The surrounding controls already offer retrying. */
  hideRetry?: boolean;
}) {
  const me = useMeOptional();
  const { can } = usePermissions();
  const canManageDevices = Boolean(me?.isPlatformAdmin) || can("devices.manage");
  const link = "text-foreground underline underline-offset-2";
  let action: ReactNode = null;
  if (failure.action === "retry" && !hideRetry && onRetry) {
    action = <button type="button" className={link} onClick={onRetry}>重试</button>;
  } else if (failure.action === "reconnect" && !hideRetry && (onReconnect ?? onRetry)) {
    action = <button type="button" className={link} onClick={onReconnect ?? onRetry}>重新连接</button>;
  } else if (failure.action === "device_login" && !hideRetry && onDeviceLogin) {
    action = <button type="button" className={link} onClick={onDeviceLogin}>用设备码登录</button>;
  } else if (failure.action === "recover" && onRecover) {
    action = <button type="button" className={link} onClick={onRecover}>检查认证恢复</button>;
  } else if (failure.action === "devices" && canManageDevices) {
    action = <Link href="/dashboard/runners" className={link}>查看设备</Link>;
  }
  const message = <span role="alert" className="text-destructive">{failure.message}</span>;
  return (
    <span className="mt-0.5 flex flex-wrap items-center gap-x-2 text-caption">
      {failure.detail ? (
        <Tooltip content={failure.detail}>
          <span tabIndex={0} className="cursor-help rounded-[2px] outline-none focus-visible:ring-1 focus-visible:ring-ring">{message}</span>
        </Tooltip>
      ) : message}
      {action}
    </span>
  );
}

type DevicePanelOptions = {
  profileId?: string;
  autoStart?: boolean;
  disabled?: boolean;
  onLoginSaved?: () => void;
  /** Render as a sign-in dialog instead of inline. It starts an attempt each time it opens. */
  dialog?: { open: boolean; onOpenChange: (open: boolean) => void; title: string };
  /** Opens the auth recovery flow for errors that need it. Without it they only say so. */
  onRecover?: () => void;
};

export function CodexDevicePanel({ agentId, ...options }: DevicePanelOptions & { agentId: AcpSettingsTarget }) {
  // Parent settings renders a fresh target object on every render. Key by its
  // identity so polling is stable, and switching Spaces unmounts all old work.
  const targetKey = typeof agentId === "string" ? `agent:${agentId}` : `space:${agentId.spaceId}`;
  return <CodexDeviceAttemptPanel key={`${targetKey}:${options.profileId}`} targetKey={targetKey} {...options} />;
}

function CodexDeviceAttemptPanel({ targetKey, onLoginSaved, disabled, profileId = "codex", autoStart, dialog, onRecover }: DevicePanelOptions & { targetKey: string }) {
  const [snap, setSnap] = useState<AcpDeviceAttempt | null>(null);
  const [failure, setFailure] = useState<AcpAuthFailure | null>(null);
  const [cancelUnconfirmed, setCancelUnconfirmed] = useState(false);
  const error = failure?.message ?? null;
  const [busy, setBusy] = useState<"load" | "start" | "node" | "cancel" | null>(null);
  const [nodeCode, setNodeCode] = useState("");
  const generation = useRef(0);
  const request = useRef<AbortController | null>(null);
  const mounted = useRef(false);
  const reported = useRef<string | null>(null);
  useEffect(() => {
    if (!snap || disabled || !onLoginSaved || snap.status !== "success" || reported.current === snap.attemptId) return;
    reported.current = snap.attemptId;
    onLoginSaved();
  }, [snap, onLoginSaved, disabled]);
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
          const next = classifyAcpAuthError(err);
          // A concurrent background poll may win the CAS or finish after the
          // browser times out. Re-read the same attempt only until its expiry.
          if (next.kind === "conflict" || next.kind === "timeout") {
            setSnap(loginPollDelay(snap) === null ? expiredLogin(snap) : { ...snap, nextPollAt: undefined });
            return;
          }
          setFailure(next);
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
    setFailure(null);
    setCancelUnconfirmed(false);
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
          setFailure(null);
        } else {
          setFailure(classifyAcpAuthError(err));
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
    if (dialog || !autoStart || disabled || busy || request.current || prompted.current || error || snap) return;
    prompted.current = true;
    void start();
  }, [dialog, autoStart, disabled, busy, error, snap]);

  // A dialog opens ready to use: show the pending code, or ask for a new one.
  const dialogOpen = dialog?.open ?? false;
  const openedRef = useRef(false);
  useEffect(() => {
    if (!dialogOpen) {
      openedRef.current = false;
      return;
    }
    // The mount probe may still hold the request; wait for it to settle.
    if (openedRef.current || busy || request.current) return;
    openedRef.current = true;
    if (snap?.status === "pending") return;
    void start();
  }, [dialogOpen, busy, snap]);

  /** Resolves true once the server confirms the attempt is no longer pending. */
  const cancel = async (): Promise<boolean> => {
    if (!snap || snap.status !== "pending" || busy) return false;
    const attemptId = snap.attemptId;
    const current = ++generation.current;
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setBusy("cancel");
    setFailure(null);
    try {
      const result = await cancelAcpDeviceLogin(target(), profileId, attemptId, controller.signal);
      if (!mounted.current || controller.signal.aborted || generation.current !== current) return false;
      const confirmed = result.device;
      if (confirmed?.attemptId !== attemptId) throw new Error("服务端尚未确认取消");
      // A late cancellation can observe success or a write still in progress.
      // Only the latter may schedule one more status read.
      setSnap(confirmed);
      if (confirmed.status === "pending") {
        toast.info("凭据正在保存，无法取消。正在等待保存结果。");
        return false;
      }
      return true;
    } catch (err) {
      if (mounted.current && !controller.signal.aborted && generation.current === current) {
        // Keep the attempt, its code and retry controls until cancellation is
        // confirmed. Aborting a browser fetch does not cancel server-side work.
        const reason = classifyAcpAuthError(err);
        setFailure({ ...reason, message: `取消未确认：${reason.message}` });
        setCancelUnconfirmed(true);
      }
      return false;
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
    : pending ? `等待确认${Number.isFinite(expiry) ? `，代码在 ${new Date(expiry).toLocaleTimeString()} 前有效` : "…"}`
    : snap.status === "success" ? "已登录，凭据已保存。"
    : null;
  // A finished attempt that didn't sign in. Its stored code decides the next step.
  const attemptFailure = snap && !onNode && !pending && snap.status !== "success" ? loginFailure(snap) : null;
  const shown = failure ?? attemptFailure;
  // Whether the next step is simply asking for a new code.
  const canStartAgain = !shown || shown.action === "retry" || shown.action === "reconnect" || shown.action === "device_login";

  if (dialog) {
    const succeeded = !onNode && snap?.status === "success";
    const close = () => dialog.onOpenChange(false);
    const dismiss = async () => {
      if (onNode || busy === "start") {
        // Closing while a code is being fetched abandons it; the next open asks again.
        request.current?.abort();
      } else if (pending && !cancelUnconfirmed) {
        // A failed cancellation already said so; the next dismissal just closes.
        if (!(await cancel())) return;
      }
      close();
    };
    const copyAndOpen = () => {
      if (!userCode) return;
      void navigator.clipboard?.writeText(userCode).catch(() => undefined);
      if (verificationUri) window.open(verificationUri, "_blank", "noopener,noreferrer");
    };
    return (
      <Dialog open={dialog.open} onOpenChange={(next) => { if (!next) void dismiss(); }}>
        <DialogContent size="sm" showCloseButton={false}>
          <DialogHeader>
            <DialogTitle>{dialog.title}</DialogTitle>
            <DialogDescription>
              {userCode ? "在 OpenAI 授权页输入下面的代码。确认后这里会自动更新。" : "用设备码登录 OpenAI 账号。"}
            </DialogDescription>
          </DialogHeader>
          <div className="flex min-h-16 flex-col items-start justify-center gap-1">
            {userCode ? (
              <p className="font-mono text-[20px] leading-7 select-all">{userCode}</p>
            ) : busy === "load" || busy === "start" ? (
              <p role="status" className="text-body text-muted-foreground">正在获取设备码…</p>
            ) : null}
            {statusText ? <p role="status" className="text-caption text-muted-foreground">{statusText}</p> : null}
            {shown ? <AcpAuthFailureNote failure={shown} onRecover={onRecover} hideRetry /> : null}
          </div>
          <DialogFooter>
            {pending || onNode ? (
              <>
                <Button variant="secondary" loading={busy === "cancel"} onClick={() => void dismiss()}>取消</Button>
                {error && pending ? (
                  <Button disabled={!!busy} onClick={() => setFailure(null)}>重试查询</Button>
                ) : userCode ? (
                  <Button leadingIcon={ExternalLink} onClick={copyAndOpen}>{verificationUri ? "复制并打开" : "复制代码"}</Button>
                ) : null}
              </>
            ) : succeeded ? (
              <>
                <Button variant="secondary" disabled={!!busy} onClick={() => void start(true)}>切换账号</Button>
                <Button onClick={close}>完成</Button>
              </>
            ) : (
              <>
                <Button variant="secondary" onClick={close}>取消</Button>
                {!quarantined && canStartAgain ? (
                  <Button loading={busy === "load" || busy === "start"} disabled={!!busy} onClick={() => void start()}>
                    {snap || error ? "重试" : "获取设备码"}
                  </Button>
                ) : null}
              </>
            )}
          </DialogFooter>
        </DialogContent>
      </Dialog>
    );
  }

  return (
    <div className="flex flex-col items-start gap-2">
      {userCode ? (
        <p className="text-caption text-muted-foreground">
          {verificationUri ? <>
            打开{" "}<a href={verificationUri} target="_blank" rel="noreferrer" className="text-foreground underline underline-offset-2">{verificationUri}</a>，
          </> : null}
          输入代码 <span className="font-mono text-foreground select-all">{userCode}</span>
        </p>
      ) : null}
      {statusText ? <p className="text-caption text-muted-foreground" role="status">{statusText}</p> : null}
      {shown ? <AcpAuthFailureNote failure={shown} onRecover={onRecover} hideRetry /> : null}
      <div className="flex flex-wrap gap-2">
        {onNode ? <Button variant="ghost" size="compact" onClick={() => request.current?.abort()}>取消登录</Button>
        : pending ? <>
          {error ? <Button variant="secondary" size="compact" disabled={!!busy} onClick={() => setFailure(null)}>重试查询</Button> : null}
          <Button variant="ghost" size="compact" loading={busy === "cancel"} disabled={!!busy} onClick={() => void cancel()}>
            取消登录
          </Button>
        </> : !quarantined && canStartAgain ? (
          <>
          <Button variant="secondary" size="compact" loading={busy === "start" || busy === "load"} disabled={!!busy || disabled} onClick={() => void start()}>
            登录
          </Button>
          <Button variant="ghost" size="compact" disabled={!!busy || disabled} onClick={() => void start(true)}>
            重新授权或切换账号
          </Button>
          </>
        ) : null}
      </div>
    </div>
  );
}
