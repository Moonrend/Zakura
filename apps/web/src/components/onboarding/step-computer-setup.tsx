"use client";

import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import {
  ArrowLeft,
  ArrowRight,
  Check,
  Cloud,
  Container,
  Loader2,
  Play,
  RefreshCw,
  Server,
  Terminal,
  type LucideIcon,
} from "lucide-react";
import { toast } from "sonner";
import { RunnerInstallPanel } from "@/components/runner-install-panel";
import { SettingsHeader } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { FluidItem, FluidList } from "@/components/ui/fluid-hover";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import {
  createRuntimeNode,
  listRuntimeNodes,
  type RunnerInstallPackage,
  type RuntimeNode,
} from "@/lib/runners";
import { validateSaaSSSHHost } from "@/lib/saas-policy";
import {
  createWorkspaceDisk,
  listWorkspaceDisks,
  workspaceDiskNodeUnavailableReason,
  type WorkspaceDisk,
} from "@/lib/workspace-disks";
import { cn } from "@/lib/utils";

type OnboardingSpace = {
  id: string;
  name: string;
  slug: string;
  mcpUrl: string;
};

type ServerComputerState = {
  computer: { id: string };
  workspaceOperation?: { operation: string };
  workspaceDisk?: WorkspaceDisk | null;
  space: {
    runtimeNodeId: string | null;
    workspaceKind: string;
    enableComputer: boolean;
    workspaceStatus: string;
    lastError: string | null;
    workspaceGeneration?: number;
  };
};

type AttachedComputerRow = {
  id: string;
  name: string;
  provider: "server" | "remote_agent" | "ssh" | "temporary" | "e2b" | "railway";
  role?: "server" | "attached";
};

type SandboxProviderId = "e2b" | "railway" | "ssh";

export type ComputerSetupSummary = {
  configured: boolean;
  label: string | null;
};

type Props = {
  space: OnboardingSpace | null;
  isSaaS?: boolean;
  busy?: boolean;
  onBack: () => void;
  onContinue: () => void;
  onConfigured?: () => void;
  onSummaryChange?: (summary: ComputerSetupSummary) => void;
};

type ComputerTab = "workspace" | "runner" | "sandbox";

const WORKSPACE_STATUS_LABELS: Record<string, string> = {
  running: "运行中",
  starting: "启动中",
  ready: "已就绪（按需启动）",
  idle: "已就绪（按需启动）",
  stopped: "已停止",
  error: "启动异常",
};

const SANDBOX_PROVIDERS: ReadonlyArray<{
  id: SandboxProviderId;
  label: string;
  note: string;
  icon: LucideIcon;
}> = [
  {
    id: "e2b",
    label: "E2B 云沙箱",
    note: "按会话隔离，空闲自动回收",
    icon: Cloud,
  },
  {
    id: "railway",
    label: "Railway VM",
    note: "托管虚拟机，自动生成密钥",
    icon: Container,
  },
  {
    id: "ssh",
    label: "远程 SSH 主机",
    note: "指纹固定的公网开发机",
    icon: Terminal,
  },
];

function summarizeComputerState(
  serverState: ServerComputerState | null,
  nodes: RuntimeNode[],
  attached: AttachedComputerRow[],
): ComputerSetupSummary {
  if (serverState?.space.runtimeNodeId) {
    const boundNode = nodes.find(
      (n) => n.id === serverState.space.runtimeNodeId,
    );
    const status = serverState.space.workspaceStatus;
    const baseName = boundNode?.name || "隔离容器";
    const label =
      status === "running"
        ? `${baseName}（运行中）`
        : status === "starting"
          ? `${baseName}（启动中）`
          : baseName;
    return { configured: true, label };
  }
  if (attached.length > 0) {
    const first = attached[0]?.name || "云端电脑";
    return {
      configured: true,
      label:
        attached.length > 1 ? `${first} +${attached.length - 1}` : first,
    };
  }
  return { configured: false, label: null };
}

export function StepComputerSetup({
  space,
  isSaaS = false,
  busy = false,
  onBack,
  onContinue,
  onConfigured,
  onSummaryChange,
}: Props) {
  const [loading, setLoading] = useState(true);
  const [tab, setTab] = useState<ComputerTab>("workspace");
  const [serverState, setServerState] = useState<ServerComputerState | null>(
    null,
  );
  const [nodes, setNodes] = useState<RuntimeNode[]>([]);
  const [disks, setDisks] = useState<WorkspaceDisk[]>([]);
  const [attached, setAttached] = useState<AttachedComputerRow[]>([]);
  const [selectedNodeId, setSelectedNodeId] = useState("");
  const [actionBusy, setActionBusy] = useState(false);

  // 远程节点接入状态
  const [runnerName, setRunnerName] = useState(
    isSaaS ? "远程云工作站" : "工作区节点",
  );
  const [createdRunner, setCreatedRunner] = useState<{
    nodeId: string;
    name: string;
    install: RunnerInstallPackage;
  } | null>(null);

  // 云沙箱 / SSH 附加电脑状态
  const [sandboxProvider, setSandboxProvider] =
    useState<SandboxProviderId>("e2b");
  const [sandboxName, setSandboxName] = useState("云端沙箱");
  const [e2bKey, setE2bKey] = useState("");
  const [e2bTemplate, setE2bTemplate] = useState("base");
  const [railwayToken, setRailwayToken] = useState("");
  const [railwayEnvironmentId, setRailwayEnvironmentId] = useState("");
  const [sshHost, setSshHost] = useState("");
  const [sshUser, setSshUser] = useState("root");
  const [sshPort, setSshPort] = useState("22");
  const [sshFingerprint, setSshFingerprint] = useState("");
  const [sshPrivateKey, setSshPrivateKey] = useState("");

  const spaceBase = space
    ? `/api/spaces/${encodeURIComponent(space.id)}`
    : null;

  const refreshAll = useCallback(
    async (silent = false) => {
      if (!space || !spaceBase) {
        setLoading(false);
        return;
      }
      if (!silent) setLoading(true);
      try {
        const [compRes, nodesRes, disksRes, attachedRes] =
          await Promise.allSettled([
            api<ServerComputerState>(`${spaceBase}/computer`, {
              cacheTtlMs: false,
            }),
            listRuntimeNodes(),
            listWorkspaceDisks(space.id),
            api<AttachedComputerRow[]>(`${spaceBase}/computers`, {
              cacheTtlMs: false,
            }),
          ]);

        const nextServer =
          compRes.status === "fulfilled" ? compRes.value : null;
        const nextNodes =
          nodesRes.status === "fulfilled" ? nodesRes.value : [];
        const nextDisks =
          disksRes.status === "fulfilled" ? disksRes.value.disks : [];
        const nextAttached =
          attachedRes.status === "fulfilled"
            ? attachedRes.value.filter(
                (item) => item.role !== "server" && item.provider !== "server",
              )
            : [];

        setServerState(nextServer);
        setNodes(nextNodes);
        setDisks(nextDisks);
        setAttached(nextAttached);

        const readyNodes = nextNodes.filter(
          (node) => !workspaceDiskNodeUnavailableReason(node),
        );
        setSelectedNodeId((prev) => {
          if (prev && readyNodes.some((n) => n.id === prev)) return prev;
          return readyNodes[0]?.id ?? "";
        });

        onSummaryChange?.(
          summarizeComputerState(nextServer, nextNodes, nextAttached),
        );
      } finally {
        if (!silent) setLoading(false);
      }
    },
    [onSummaryChange, space, spaceBase],
  );

  useEffect(() => {
    void refreshAll(false);
  }, [refreshAll]);

  const onlineWorkspaceNodes = useMemo(
    () => nodes.filter((node) => !workspaceDiskNodeUnavailableReason(node)),
    [nodes],
  );

  // 若暂无在线工作区节点，默认聚焦到“接入远程节点”或“云沙箱”
  useEffect(() => {
    if (
      !loading &&
      !serverState?.space.runtimeNodeId &&
      onlineWorkspaceNodes.length === 0 &&
      tab === "workspace"
    ) {
      setTab(isSaaS ? "sandbox" : "runner");
    }
  }, [
    isSaaS,
    loading,
    onlineWorkspaceNodes.length,
    serverState?.space.runtimeNodeId,
    tab,
  ]);

  // 轮询等待新创建的远程节点上线，或工作区启动中状态更新
  const createdRunnerNode = useMemo(
    () =>
      createdRunner
        ? (nodes.find((n) => n.id === createdRunner.nodeId) ?? null)
        : null,
    [createdRunner, nodes],
  );

  useEffect(() => {
    const waitingRunner =
      Boolean(createdRunner) && createdRunnerNode?.status !== "online";
    const waitingWorkspace =
      Boolean(serverState?.workspaceOperation) ||
      serverState?.space.workspaceStatus === "starting";
    if (!waitingRunner && !waitingWorkspace) return;

    const timer = window.setInterval(() => {
      void refreshAll(true);
    }, 3000);
    return () => window.clearInterval(timer);
  }, [
    createdRunner,
    createdRunnerNode?.status,
    refreshAll,
    serverState?.space.workspaceStatus,
    serverState?.workspaceOperation,
  ]);

  const workspaceInitialized = Boolean(serverState?.space.runtimeNodeId);
  const summary = useMemo(
    () => summarizeComputerState(serverState, nodes, attached),
    [attached, nodes, serverState],
  );

  async function initializeWorkspaceOnNode(targetNodeId: string) {
    if (!space || !spaceBase || !targetNodeId) {
      toast.error("请先选择一个在线运行节点");
      return;
    }
    setActionBusy(true);
    try {
      const reusableDisk = disks.find(
        (d) =>
          d.nodeId === targetNodeId &&
          d.state === "available" &&
          !d.attachedInstanceId &&
          Boolean(d.verifiedAt),
      );
      const disk = reusableDisk
        ? reusableDisk
        : (await createWorkspaceDisk(space.id, "工作区数据", targetNodeId)).disk;

      if (!disk || disk.state !== "available") {
        throw new Error("数据盘尚未就绪，请稍后重试");
      }

      await api(`${spaceBase}/computer/config`, {
        method: "PUT",
        json: {
          diskId: disk.id,
          workspaceKind: "container",
          enableComputer: true,
        },
      });

      // 尝试立即拉起工作区容器；若镜像拉取耗时较长也不阻塞绑定结果
      await api(`${spaceBase}/computer/start`, {
        method: "POST",
        json: {},
      }).catch(() => null);

      await refreshAll(true);
      onConfigured?.();
      toast.success("空间容器工作区已启用");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "初始化工作区失败");
    } finally {
      setActionBusy(false);
    }
  }

  async function startExistingWorkspace() {
    if (!spaceBase) return;
    setActionBusy(true);
    try {
      await api(`${spaceBase}/computer/start`, {
        method: "POST",
        json: {},
      });
      await refreshAll(true);
      toast.success("已发送启动指令");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "启动失败");
    } finally {
      setActionBusy(false);
    }
  }

  async function handleCreateRunner(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = runnerName.trim();
    if (!trimmed) {
      toast.error("请填写节点名称");
      return;
    }
    setActionBusy(true);
    try {
      const res = await createRuntimeNode({
        name: trimmed,
        kind: "computer",
      });
      if (!res.install) {
        throw new Error("未能生成节点安装脚本，请前往运行节点页面查看");
      }
      setCreatedRunner({
        nodeId: res.node.id,
        name: res.node.name,
        install: res.install,
      });
      await refreshAll(true);
      toast.success("已生成节点安装命令，在目标机器执行后将自动连线");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "创建节点失败");
    } finally {
      setActionBusy(false);
    }
  }

  async function handleAttachSandbox(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!spaceBase) return;
    const trimmedName = sandboxName.trim();
    if (!trimmedName) {
      toast.error("请填写电脑名称");
      return;
    }

    const config: Record<string, string> = {};
    if (sandboxProvider === "e2b") {
      if (!e2bKey.trim()) {
        toast.error("请填写 E2B API Key");
        return;
      }
      config.apiKey = e2bKey.trim();
      config.template = e2bTemplate.trim() || "base";
    } else if (sandboxProvider === "railway") {
      if (!railwayToken.trim() || !railwayEnvironmentId.trim()) {
        toast.error("请填写 Railway API Token 与 Environment ID");
        return;
      }
      config.apiKey = railwayToken.trim();
      config.template = railwayEnvironmentId.trim();
    } else {
      const host = sshHost.trim();
      if (!host || !sshUser.trim() || !sshFingerprint.trim() || !sshPrivateKey.trim()) {
        toast.error("请完整填写 SSH 主机、用户名、主机指纹与私钥");
        return;
      }
      const saasErr = validateSaaSSSHHost(host, isSaaS);
      if (saasErr) {
        toast.error(saasErr);
        return;
      }
      config.host = host;
      config.user = sshUser.trim();
      if (sshPort.trim()) config.port = sshPort.trim();
      config.hostKeyFingerprint = sshFingerprint.trim();
      config.privateKey = sshPrivateKey.trim();
    }

    setActionBusy(true);
    try {
      await api(`${spaceBase}/computers`, {
        method: "POST",
        json: {
          name: trimmedName,
          provider: sandboxProvider,
          runtimeNodeId: "",
          idleSeconds: 900,
          maxLifetimeSeconds: 3600,
          config,
        },
      });
      setE2bKey("");
      setRailwayToken("");
      setSshPrivateKey("");
      await refreshAll(true);
      onConfigured?.();
      toast.success("电脑环境已添加到空间");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : "添加电脑失败");
    } finally {
      setActionBusy(false);
    }
  }

  const boundNode = useMemo(
    () =>
      serverState?.space.runtimeNodeId
        ? (nodes.find((n) => n.id === serverState.space.runtimeNodeId) ?? null)
        : null,
    [nodes, serverState?.space.runtimeNodeId],
  );

  const disabled = busy || actionBusy;

  return (
    <div className="mx-auto w-full max-w-2xl space-y-6">
      <SettingsHeader
        title="配置电脑环境"
        description={
          isSaaS
            ? "启用云端隔离容器、云沙箱或授权远程节点；纯对话与远程 MCP 可直接跳过。"
            : "为默认空间绑定容器工作区或远程电脑，以支持代码执行、文件读写与桌面操作。"
        }
      />

      {workspaceInitialized && serverState ? (
        <section className="overflow-hidden rounded-2xl bg-card shadow-surface-2">
          <div className="flex flex-wrap items-center justify-between gap-3 px-5 py-4">
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <Check className="size-4 shrink-0 text-success" />
                <p className="truncate text-sm font-medium text-foreground">
                  {boundNode?.name ?? "空间隔离容器工作区"}
                </p>
              </div>
              <p className="mt-0.5 text-xs text-muted-foreground">
                {WORKSPACE_STATUS_LABELS[serverState.space.workspaceStatus] ??
                  "容器已绑定"}{" "}
                · 容器隔离运行，持久数据盘已就绪
              </p>
            </div>

            <div className="flex items-center gap-2">
              <Button
                type="button"
                size="sm"
                variant="ghost"
                disabled={disabled}
                onClick={() => void refreshAll(true)}
              >
                <RefreshCw className="size-3.5" />
                刷新
              </Button>
              {serverState.space.workspaceStatus !== "running" &&
              serverState.space.workspaceStatus !== "starting" ? (
                <Button
                  type="button"
                  size="sm"
                  variant="outline"
                  disabled={disabled}
                  onClick={() => void startExistingWorkspace()}
                >
                  {actionBusy ? (
                    <Loader2 className="size-3.5 animate-spin" />
                  ) : (
                    <Play className="size-3.5" />
                  )}
                  启动容器
                </Button>
              ) : null}
            </div>
          </div>

          {attached.length > 0 ? (
            <div className="border-t border-border/60 px-5 py-3 text-xs text-muted-foreground">
              已附加电脑：{attached.map((item) => item.name).join("、")}
            </div>
          ) : null}
        </section>
      ) : (
        <Tabs
          value={tab}
          onValueChange={(val) => setTab(val as ComputerTab)}
          className="space-y-3.5"
        >
          <div className="flex flex-wrap items-center justify-between gap-2">
            <TabsList>
              <TabsTrigger value="workspace">空间工作区</TabsTrigger>
              <TabsTrigger value="sandbox">云沙箱 / SSH</TabsTrigger>
              <TabsTrigger value="runner">接入远程节点</TabsTrigger>
            </TabsList>

            <span className="text-xs tabular-nums text-muted-foreground">
              {summary.configured
                ? `已就绪 · ${summary.label}`
                : "可选步骤"}
            </span>
          </div>

          {/* Tab 1: 在线容器节点一键初始化空间主工作区 */}
          <TabsContent value="workspace" className="mt-0">
            <section className="overflow-hidden rounded-2xl bg-card shadow-surface-2">
              {loading ? (
                <div className="flex items-center justify-center gap-2 p-8 text-xs text-muted-foreground">
                  <Loader2 className="size-3.5 animate-spin" />
                  正在检测可用运行节点…
                </div>
              ) : onlineWorkspaceNodes.length > 0 ? (
                <div className="space-y-4 p-4 sm:p-5">
                  <div className="space-y-2">
                    <Label>选择运行节点</Label>
                    <FluidList
                      axis="y"
                      highlightClassName="rounded-xl"
                      className="space-y-1"
                    >
                      {onlineWorkspaceNodes.map((node) => {
                        const selected = selectedNodeId === node.id;
                        const shared =
                          node.isShared || node.access === "shared";
                        return (
                          <FluidItem key={node.id}>
                            <button
                              type="button"
                              aria-pressed={selected}
                              disabled={disabled}
                              onClick={() => setSelectedNodeId(node.id)}
                              className={cn(
                                "flex w-full items-center justify-between gap-3 rounded-xl px-3.5 py-2.5 text-left transition-colors",
                                selected
                                  ? "bg-selected/60 text-foreground"
                                  : "text-foreground/85 hover:bg-hover",
                              )}
                            >
                              <div className="flex min-w-0 items-center gap-2.5">
                                <Server className="size-4 shrink-0 text-muted-foreground" />
                                <div className="min-w-0">
                                  <p className="truncate text-sm font-medium">
                                    {node.name}
                                  </p>
                                  <p className="truncate text-xs text-muted-foreground">
                                    {shared
                                      ? "平台托管集群 · 独立容器与数据盘隔离"
                                      : "专属在线节点 · 容器隔离"}
                                  </p>
                                </div>
                              </div>
                              {selected ? (
                                <Check className="size-4 shrink-0 text-foreground" />
                              ) : null}
                            </button>
                          </FluidItem>
                        );
                      })}
                    </FluidList>
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-3 border-t border-border/60 pt-3.5">
                    <p className="text-xs text-muted-foreground">
                      将自动分配持久化数据盘并启用隔离容器环境。
                    </p>
                    <Button
                      type="button"
                      disabled={disabled || !selectedNodeId}
                      onClick={() =>
                        void initializeWorkspaceOnNode(selectedNodeId)
                      }
                    >
                      {actionBusy ? (
                        <Loader2 className="size-4 animate-spin" />
                      ) : null}
                      启用空间工作区
                    </Button>
                  </div>
                </div>
              ) : (
                <div className="space-y-3 p-5">
                  <div>
                    <p className="text-sm font-medium text-foreground">
                      暂无在线的容器工作区节点
                    </p>
                    <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
                      {isSaaS
                        ? "当前未分配托管容器节点。你可以直接添加 E2B / Railway 云沙箱，或在自有云服务器上接入远程节点。"
                        : "请先在自有服务器或工作站上接入 Runner 节点（需启用 Docker），或改用云沙箱。"}
                    </p>
                  </div>
                  <div className="flex flex-wrap gap-2">
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      onClick={() => setTab("sandbox")}
                    >
                      使用云沙箱 / SSH
                    </Button>
                    <Button
                      type="button"
                      size="sm"
                      variant="outline"
                      onClick={() => setTab("runner")}
                    >
                      接入远程节点
                    </Button>
                  </div>
                </div>
              )}
            </section>
          </TabsContent>

          {/* Tab 2: 云沙箱 / 公网 SSH 主机 */}
          <TabsContent value="sandbox" className="mt-0">
            <section className="overflow-hidden rounded-2xl bg-card shadow-surface-2">
              <form
                onSubmit={handleAttachSandbox}
                className="space-y-4 p-4 sm:p-5"
              >
                <FluidList
                  axis="xy"
                  gapClick={{ maxDistance: 12 }}
                  highlightClassName="rounded-xl"
                  className="grid gap-1.5 sm:grid-cols-3"
                >
                  {SANDBOX_PROVIDERS.map((item) => {
                    const selected = sandboxProvider === item.id;
                    const Icon = item.icon;
                    return (
                      <FluidItem key={item.id}>
                        <button
                          type="button"
                          aria-pressed={selected}
                          disabled={disabled}
                          onClick={() => {
                            setSandboxProvider(item.id);
                            setSandboxName(
                              item.id === "e2b"
                                ? "E2B 沙箱"
                                : item.id === "railway"
                                  ? "Railway VM"
                                  : "远程开发机",
                            );
                          }}
                          className={cn(
                            "flex h-full w-full flex-col items-start gap-1 rounded-xl p-3 text-left transition-colors",
                            selected ? "bg-selected/60" : "hover:bg-hover",
                          )}
                        >
                          <Icon className="size-4 text-muted-foreground" />
                          <span className="text-xs font-medium text-foreground">
                            {item.label}
                          </span>
                          <span className="text-[11px] leading-snug text-muted-foreground">
                            {item.note}
                          </span>
                        </button>
                      </FluidItem>
                    );
                  })}
                </FluidList>

                <div className="space-y-1.5">
                  <Label htmlFor="onboarding-sandbox-name">名称</Label>
                  <Input
                    id="onboarding-sandbox-name"
                    value={sandboxName}
                    onChange={(e) => setSandboxName(e.target.value)}
                    placeholder="例如：E2B 沙箱"
                    disabled={disabled}
                  />
                </div>

                {sandboxProvider === "e2b" ? (
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div className="space-y-1.5">
                      <Label htmlFor="onboarding-e2b-key">E2B API Key</Label>
                      <Input
                        id="onboarding-e2b-key"
                        type="password"
                        value={e2bKey}
                        onChange={(e) => setE2bKey(e.target.value)}
                        placeholder="e2b_..."
                        autoComplete="new-password"
                        disabled={disabled}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="onboarding-e2b-template">沙箱模板</Label>
                      <Input
                        id="onboarding-e2b-template"
                        value={e2bTemplate}
                        onChange={(e) => setE2bTemplate(e.target.value)}
                        placeholder="base"
                        disabled={disabled}
                      />
                    </div>
                  </div>
                ) : sandboxProvider === "railway" ? (
                  <div className="grid gap-3 sm:grid-cols-2">
                    <div className="space-y-1.5">
                      <Label htmlFor="onboarding-railway-token">
                        Railway API Token
                      </Label>
                      <Input
                        id="onboarding-railway-token"
                        type="password"
                        value={railwayToken}
                        onChange={(e) => setRailwayToken(e.target.value)}
                        autoComplete="new-password"
                        disabled={disabled}
                      />
                    </div>
                    <div className="space-y-1.5">
                      <Label htmlFor="onboarding-railway-env">
                        Environment ID
                      </Label>
                      <Input
                        id="onboarding-railway-env"
                        value={railwayEnvironmentId}
                        onChange={(e) =>
                          setRailwayEnvironmentId(e.target.value)
                        }
                        placeholder="Railway 环境 ID"
                        disabled={disabled}
                      />
                    </div>
                  </div>
                ) : (
                  <div className="space-y-3">
                    <div className="grid gap-3 sm:grid-cols-2">
                      <div className="space-y-1.5">
                        <Label htmlFor="onboarding-ssh-host">主机地址</Label>
                        <Input
                          id="onboarding-ssh-host"
                          value={sshHost}
                          onChange={(e) => setSshHost(e.target.value)}
                          placeholder={
                            isSaaS
                              ? "vm.example.com"
                              : "10.0.0.5 或 vm.example.com"
                          }
                          autoComplete="off"
                          disabled={disabled}
                        />
                      </div>
                      <div className="grid grid-cols-2 gap-2">
                        <div className="space-y-1.5">
                          <Label htmlFor="onboarding-ssh-user">用户名</Label>
                          <Input
                            id="onboarding-ssh-user"
                            value={sshUser}
                            onChange={(e) => setSshUser(e.target.value)}
                            placeholder="root"
                            autoComplete="off"
                            disabled={disabled}
                          />
                        </div>
                        <div className="space-y-1.5">
                          <Label htmlFor="onboarding-ssh-port">端口</Label>
                          <Input
                            id="onboarding-ssh-port"
                            inputMode="numeric"
                            value={sshPort}
                            onChange={(e) => setSshPort(e.target.value)}
                            placeholder="22"
                            autoComplete="off"
                            disabled={disabled}
                          />
                        </div>
                      </div>
                    </div>

                    <div className="space-y-1.5">
                      <Label htmlFor="onboarding-ssh-fp">
                        主机公钥指纹（SHA256）
                      </Label>
                      <Input
                        id="onboarding-ssh-fp"
                        value={sshFingerprint}
                        onChange={(e) => setSshFingerprint(e.target.value)}
                        placeholder="SHA256:..."
                        spellCheck={false}
                        autoComplete="off"
                        disabled={disabled}
                      />
                    </div>

                    <div className="space-y-1.5">
                      <Label htmlFor="onboarding-ssh-key">SSH 私钥</Label>
                      <Textarea
                        id="onboarding-ssh-key"
                        value={sshPrivateKey}
                        onChange={(e) => setSshPrivateKey(e.target.value)}
                        placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                        spellCheck={false}
                        className="min-h-24 font-mono text-xs"
                        disabled={disabled}
                      />
                    </div>
                  </div>
                )}

                <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
                  <p className="text-xs text-muted-foreground">
                    {isSaaS && sandboxProvider === "ssh"
                      ? "SaaS 模式仅允许连接具备公网地址的远程主机。"
                      : "凭证经空间级加密存储，仅在会话调用工具时按需连接。"}
                  </p>
                  <Button type="submit" disabled={disabled}>
                    {actionBusy ? (
                      <Loader2 className="size-4 animate-spin" />
                    ) : null}
                    保存电脑配置
                  </Button>
                </div>
              </form>

              {attached.length > 0 ? (
                <div className="flex items-center gap-2 border-t border-border/60 px-5 py-3 text-xs text-foreground/90">
                  <Check className="size-3.5 shrink-0 text-success" />
                  <span>
                    已添加：{attached.map((item) => item.name).join("、")}
                  </span>
                </div>
              ) : null}
            </section>
          </TabsContent>

          {/* Tab 3: 接入远程 Runner 节点 */}
          <TabsContent value="runner" className="mt-0">
            <section className="overflow-hidden rounded-2xl bg-card shadow-surface-2">
              {!createdRunner ? (
                <form
                  onSubmit={handleCreateRunner}
                  className="space-y-4 p-4 sm:p-5"
                >
                  <div className="space-y-1.5">
                    <Label htmlFor="onboarding-runner-name">节点名称</Label>
                    <Input
                      id="onboarding-runner-name"
                      value={runnerName}
                      onChange={(e) => setRunnerName(e.target.value)}
                      placeholder="例如：云服务器-01"
                      disabled={disabled}
                    />
                    <p className="text-xs leading-relaxed text-muted-foreground">
                      {isSaaS
                        ? "在你的远程云主机上安装轻量 Runner 代理，通过加密反向通道托管隔离容器，平台不会读取当前浏览器所在本机信息。"
                        : "在装有 Docker 的机器上执行一键安装命令，上线后即可作为空间容器工作区节点。"}
                    </p>
                  </div>

                  <div className="flex justify-end">
                    <Button type="submit" disabled={disabled}>
                      {actionBusy ? (
                        <Loader2 className="size-4 animate-spin" />
                      ) : null}
                      生成接入命令
                    </Button>
                  </div>
                </form>
              ) : (
                <div className="space-y-4 p-4 sm:p-5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div>
                      <p className="text-sm font-medium text-foreground">
                        {createdRunner.name}
                      </p>
                      <p className="mt-0.5 text-xs text-muted-foreground">
                        {createdRunnerNode?.status === "online"
                          ? workspaceDiskNodeUnavailableReason(createdRunnerNode)
                            ? `节点已上线 · ${workspaceDiskNodeUnavailableReason(createdRunnerNode)}`
                            : "节点已上线，可立即启用空间容器工作区"
                          : "在目标机器执行下方命令，正在等待节点连线…"}
                      </p>
                    </div>

                    {createdRunnerNode?.status === "online" ? (
                      <Button
                        type="button"
                        size="sm"
                        disabled={
                          disabled ||
                          Boolean(workspaceDiskNodeUnavailableReason(createdRunnerNode))
                        }
                        onClick={() =>
                          void initializeWorkspaceOnNode(createdRunnerNode.id)
                        }
                      >
                        {actionBusy ? (
                          <Loader2 className="size-3.5 animate-spin" />
                        ) : (
                          <Check className="size-3.5" />
                        )}
                        在此节点启用工作区
                      </Button>
                    ) : (
                      <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
                        <Loader2 className="size-3.5 animate-spin" />
                        等待上线
                      </span>
                    )}
                  </div>

                  <RunnerInstallPanel install={createdRunner.install} compact />
                </div>
              )}
            </section>
          </TabsContent>
        </Tabs>
      )}

      <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
        <Button
          type="button"
          variant="ghost"
          disabled={disabled}
          onClick={onBack}
        >
          <ArrowLeft className="size-4" />
          上一步
        </Button>

        <Button type="button" disabled={disabled} onClick={onContinue}>
          {summary.configured ? "下一步：创建助手" : "暂不配置，创建助手"}
          <ArrowRight className="size-4" />
        </Button>
      </div>
    </div>
  );
}
