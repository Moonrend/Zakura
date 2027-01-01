"use client";

import { WorkspaceResources, availableResources, standardResources } from "@/components/workspace-resources";

import { useCallback, useEffect, useMemo, useState, type FormEvent } from "react";
import {
  Cloud,
  Container,
  RefreshCw,
  Terminal,
  type LucideIcon,
} from "lucide-react";
import { AuthField } from "@/components/auth-screen";
import {
  ChoiceList,
  OnboardingNav,
  StepMessage,
  StepPending,
} from "@/components/onboarding/onboarding-stepper";
import { RunnerInstall } from "@/components/runner-details";
import {
  EmptyState,
  SettingsRow,
  SettingsSection,
} from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioItem } from "@/components/ui/radio-group";
import { Textarea } from "@/components/ui/textarea";
import { api } from "@/lib/api";
import {
  createRuntimeNode,
  listRuntimeNodes,
  type RunnerInstallBundle,
  type RuntimeNode,
} from "@/lib/runners";
import { validateSaaSSSHHost } from "@/lib/saas-policy";
import {
  createWorkspaceDisk,
  listWorkspaceDisks,
  workspaceDiskNodeUnavailableReason,
  type WorkspaceDisk,
} from "@/lib/workspace-disks";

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
  const [resources, setResources] = useState(standardResources);
  const limitsFor = (id: string) => availableResources(resources, nodes.find(node => node.id === id)) ? resources : standardResources;
  const [actionBusy, setActionBusy] = useState(false);
  const [actionError, setActionError] = useState<string | null>(null);

  // 远程节点接入状态
  const [runnerName, setRunnerName] = useState(
    isSaaS ? "远程云工作站" : "工作区节点",
  );
  const [createdRunner, setCreatedRunner] = useState<RunnerInstallBundle | null>(null);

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

  // 轮询等待新创建的远程节点上线，或工作区启动中状态更新
  const createdRunnerNode = useMemo(
    () =>
      createdRunner
        ? (nodes.find((n) => n.id === createdRunner.node.id) ?? null)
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
    setActionError(null);
    if (!space || !spaceBase || !targetNodeId) {
      setActionError("请先选择一个在线运行节点");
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
          resources: limitsFor(targetNodeId),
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
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "初始化工作区失败");
    } finally {
      setActionBusy(false);
    }
  }

  async function startExistingWorkspace() {
    if (!spaceBase) return;
    setActionError(null);
    setActionBusy(true);
    try {
      await api(`${spaceBase}/computer/start`, {
        method: "POST",
        json: {},
      });
      await refreshAll(true);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "启动失败");
    } finally {
      setActionBusy(false);
    }
  }

  async function handleCreateRunner(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const trimmed = runnerName.trim();
    setActionError(null);
    if (!trimmed) {
      setActionError("请填写节点名称");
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
        node: res.node,
        install: res.install,
        installTailscale: res.installTailscale ?? null,
      });
      await refreshAll(true);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "创建节点失败");
    } finally {
      setActionBusy(false);
    }
  }

  async function handleAttachSandbox(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!spaceBase) return;
    const trimmedName = sandboxName.trim();
    setActionError(null);
    if (!trimmedName) {
      setActionError("请填写电脑名称");
      return;
    }

    const config: Record<string, string> = {};
    if (sandboxProvider === "e2b") {
      if (!e2bKey.trim()) {
        setActionError("请填写 E2B API Key");
        return;
      }
      config.apiKey = e2bKey.trim();
      config.template = e2bTemplate.trim() || "base";
    } else if (sandboxProvider === "railway") {
      if (!railwayToken.trim() || !railwayEnvironmentId.trim()) {
        setActionError("请填写 Railway API Token 与 Environment ID");
        return;
      }
      config.apiKey = railwayToken.trim();
      config.template = railwayEnvironmentId.trim();
    } else {
      const host = sshHost.trim();
      if (!host || !sshUser.trim() || !sshFingerprint.trim() || !sshPrivateKey.trim()) {
        setActionError("请完整填写 SSH 主机、用户名、主机指纹与私钥");
        return;
      }
      const saasErr = validateSaaSSSHHost(host, isSaaS);
      if (saasErr) {
        setActionError(saasErr);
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
    } catch (err) {
      setActionError(err instanceof Error ? err.message : "添加电脑失败");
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
  const errorLine = actionError ? <StepMessage>{actionError}</StepMessage> : null;
  const attachedNames = attached.map((item) => item.name).join("、");
  const runnerUnavailable = createdRunnerNode
    ? workspaceDiskNodeUnavailableReason(createdRunnerNode)
    : null;

  return (
    <div className="flex flex-1 flex-col gap-8">
      {workspaceInitialized && serverState ? (
        <SettingsSection title="工作区">
          <SettingsRow
            label={boundNode?.name ?? "空间隔离容器工作区"}
            description={
              WORKSPACE_STATUS_LABELS[serverState.space.workspaceStatus] ??
              "容器已绑定"
            }
          >
            <Button
              type="button"
              size="compact"
              variant="ghost"
              leadingIcon={RefreshCw}
              disabled={disabled}
              onClick={() => void refreshAll(true)}
            >
              刷新
            </Button>
            {serverState.space.workspaceStatus !== "running" &&
            serverState.space.workspaceStatus !== "starting" ? (
              <Button
                type="button"
                size="compact"
                variant="secondary"
                loading={actionBusy}
                disabled={busy}
                onClick={() => void startExistingWorkspace()}
              >
                启动容器
              </Button>
            ) : null}
          </SettingsRow>
          {attached.length > 0 ? (
            <SettingsRow label="已附加电脑" description={attachedNames} />
          ) : null}
          {actionError ? <div>{errorLine}</div> : null}
        </SettingsSection>
      ) : (
        <>
          <RadioGroup
            aria-label="电脑类型"
            value={tab}
            onValueChange={(val) => {
              setTab(val as ComputerTab);
              setActionError(null);
            }}
            className="-mx-3 w-auto flex-row flex-wrap"
          >
            <RadioItem index={0} value="workspace" label="工作区" />
            <RadioItem index={1} value="sandbox" label="云沙箱或 SSH" />
            <RadioItem index={2} value="runner" label="远程节点" />
          </RadioGroup>

          {tab === "workspace" ? (
            <SettingsSection
              title="运行节点"
              description="将自动分配持久化数据盘，并启用隔离的容器环境。"
              plain
            >
              {loading ? (
                <StepPending label="正在检测可用运行节点" rows={2} />
              ) : onlineWorkspaceNodes.length > 0 ? (
                <div className="flex flex-col gap-4">
                  <ChoiceList
                    label="运行节点"
                    value={selectedNodeId}
                    onChange={setSelectedNodeId}
                    disabled={disabled}
                    options={onlineWorkspaceNodes.map((node) => ({
                      value: node.id,
                      title: node.name,
                      description:
                        node.isShared || node.access === "shared"
                          ? "平台托管集群，独立容器与数据盘"
                          : "专属在线节点，容器隔离",
                    }))}
                  />
                  <WorkspaceResources node={onlineWorkspaceNodes.find(n => n.id === selectedNodeId)} value={limitsFor(selectedNodeId)} onChange={setResources} disabled={disabled} />
                  <div className="flex flex-col items-start gap-2">
                    <Button
                      type="button"
                      variant="secondary"
                      loading={actionBusy}
                      disabled={busy || !selectedNodeId}
                      onClick={() => void initializeWorkspaceOnNode(selectedNodeId)}
                    >
                      启用空间工作区
                    </Button>
                    {errorLine}
                  </div>
                </div>
              ) : (
                <div className="rounded-xl border border-border bg-card">
                  <EmptyState
                    title="没有在线的工作区节点"
                    description={
                      isSaaS
                        ? "可以改用云沙箱，或接入远程节点。"
                        : "可以改用云沙箱，或接入一台装有 Docker 的远程节点。"
                    }
                  />
                </div>
              )}
            </SettingsSection>
          ) : null}

          {tab === "sandbox" ? (
            <form onSubmit={handleAttachSandbox} className="flex flex-col gap-6">
              <ChoiceList
                label="电脑来源"
                value={sandboxProvider}
                disabled={disabled}
                onChange={(id) => {
                  setSandboxProvider(id);
                  setActionError(null);
                  setSandboxName(
                    id === "e2b" ? "E2B 沙箱" : id === "railway" ? "Railway VM" : "远程开发机",
                  );
                }}
                options={SANDBOX_PROVIDERS.map((item) => {
                  const Icon = item.icon;
                  return {
                    value: item.id,
                    title: item.label,
                    description: item.note,
                    leading: <Icon />,
                  };
                })}
              />

              <div className="flex max-w-[28rem] flex-col gap-4">
                <AuthField label="名称" htmlFor="onboarding-sandbox-name">
                  <Input
                    id="onboarding-sandbox-name"
                    value={sandboxName}
                    onChange={(e) => setSandboxName(e.target.value)}
                    placeholder="例如：E2B 沙箱"
                    disabled={disabled}
                  />
                </AuthField>

                {sandboxProvider === "e2b" ? (
                  <>
                    <AuthField label="E2B API Key" htmlFor="onboarding-e2b-key">
                      <Input
                        id="onboarding-e2b-key"
                        type="password"
                        value={e2bKey}
                        onChange={(e) => setE2bKey(e.target.value)}
                        placeholder="e2b_..."
                        autoComplete="new-password"
                        disabled={disabled}
                      />
                    </AuthField>
                    <AuthField label="沙箱模板" htmlFor="onboarding-e2b-template">
                      <Input
                        id="onboarding-e2b-template"
                        value={e2bTemplate}
                        onChange={(e) => setE2bTemplate(e.target.value)}
                        placeholder="base"
                        disabled={disabled}
                      />
                    </AuthField>
                  </>
                ) : sandboxProvider === "railway" ? (
                  <>
                    <AuthField label="Railway API Token" htmlFor="onboarding-railway-token">
                      <Input
                        id="onboarding-railway-token"
                        type="password"
                        value={railwayToken}
                        onChange={(e) => setRailwayToken(e.target.value)}
                        autoComplete="new-password"
                        disabled={disabled}
                      />
                    </AuthField>
                    <AuthField label="Environment ID" htmlFor="onboarding-railway-env">
                      <Input
                        id="onboarding-railway-env"
                        value={railwayEnvironmentId}
                        onChange={(e) => setRailwayEnvironmentId(e.target.value)}
                        placeholder="Railway 环境 ID"
                        disabled={disabled}
                      />
                    </AuthField>
                  </>
                ) : (
                  <>
                    <AuthField label="主机地址" htmlFor="onboarding-ssh-host">
                      <Input
                        id="onboarding-ssh-host"
                        value={sshHost}
                        onChange={(e) => setSshHost(e.target.value)}
                        placeholder={isSaaS ? "vm.example.com" : "10.0.0.5 或 vm.example.com"}
                        autoComplete="off"
                        disabled={disabled}
                      />
                    </AuthField>
                    <div className="grid grid-cols-[minmax(0,1fr)_6rem] gap-3">
                      <AuthField label="用户名" htmlFor="onboarding-ssh-user">
                        <Input
                          id="onboarding-ssh-user"
                          value={sshUser}
                          onChange={(e) => setSshUser(e.target.value)}
                          placeholder="root"
                          autoComplete="off"
                          disabled={disabled}
                        />
                      </AuthField>
                      <AuthField label="端口" htmlFor="onboarding-ssh-port">
                        <Input
                          id="onboarding-ssh-port"
                          inputMode="numeric"
                          value={sshPort}
                          onChange={(e) => setSshPort(e.target.value)}
                          placeholder="22"
                          autoComplete="off"
                          disabled={disabled}
                        />
                      </AuthField>
                    </div>
                    <AuthField label="主机公钥指纹（SHA256）" htmlFor="onboarding-ssh-fp">
                      <Input
                        id="onboarding-ssh-fp"
                        value={sshFingerprint}
                        onChange={(e) => setSshFingerprint(e.target.value)}
                        placeholder="SHA256:..."
                        spellCheck={false}
                        autoComplete="off"
                        disabled={disabled}
                      />
                    </AuthField>
                    <AuthField label="SSH 私钥" htmlFor="onboarding-ssh-key">
                      <Textarea
                        id="onboarding-ssh-key"
                        value={sshPrivateKey}
                        onChange={(e) => setSshPrivateKey(e.target.value)}
                        placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                        spellCheck={false}
                        rows={4}
                        className="font-mono"
                        disabled={disabled}
                      />
                    </AuthField>
                  </>
                )}

                <div className="flex flex-col items-start gap-2">
                  <p className="text-caption text-muted-foreground">
                    {isSaaS && sandboxProvider === "ssh"
                      ? "SaaS 模式只能连接有公网地址的远程主机。"
                      : "凭证按空间加密保存，只在会话调用工具时连接。"}
                  </p>
                  <Button type="submit" variant="secondary" loading={actionBusy} disabled={busy}>
                    保存电脑配置
                  </Button>
                  {errorLine}
                </div>
              </div>

              {attached.length > 0 ? (
                <p className="text-caption text-muted-foreground">已添加：{attachedNames}</p>
              ) : null}
            </form>
          ) : null}

          {tab === "runner" ? (
            !createdRunner ? (
              <form onSubmit={handleCreateRunner} className="flex max-w-[28rem] flex-col gap-4">
                <AuthField
                  label="节点名称"
                  htmlFor="onboarding-runner-name"
                  hint={
                    isSaaS
                      ? "在目标云主机上安装 Runner，通过加密通道连接隔离容器。"
                      : "在装有 Docker 的目标电脑上执行安装命令。"
                  }
                >
                  <Input
                    id="onboarding-runner-name"
                    value={runnerName}
                    onChange={(e) => setRunnerName(e.target.value)}
                    placeholder="例如：云服务器-01"
                    disabled={disabled}
                  />
                </AuthField>
                <div className="flex flex-col items-start gap-2">
                  <Button type="submit" variant="secondary" loading={actionBusy} disabled={busy}>
                    生成接入命令
                  </Button>
                  {errorLine}
                </div>
              </form>
            ) : (
              <div className="flex flex-col gap-4">
                <SettingsSection title="远程节点">
                  {createdRunnerNode?.status === "online" && <WorkspaceResources node={createdRunnerNode} value={limitsFor(createdRunnerNode.id)} onChange={setResources} disabled={disabled} />}
                  <SettingsRow
                    label={createdRunner.node.name}
                    description={
                      createdRunnerNode?.status === "online"
                        ? runnerUnavailable
                          ? `节点已上线，${runnerUnavailable}`
                          : "节点已上线，可以启用空间工作区。"
                        : "在目标机器上执行下面的命令，节点上线后这里会更新。"
                    }
                  >
                    {createdRunnerNode?.status === "online" ? (
                      <Button
                        type="button"
                        size="compact"
                        variant="secondary"
                        loading={actionBusy}
                        disabled={busy || Boolean(runnerUnavailable)}
                        onClick={() => void initializeWorkspaceOnNode(createdRunnerNode.id)}
                      >
                        在此节点启用工作区
                      </Button>
                    ) : (
                      <span role="status" className="text-caption text-muted-foreground">
                        等待上线
                      </span>
                    )}
                  </SettingsRow>
                </SettingsSection>
                {errorLine}
                {createdRunnerNode?.status !== "online" && !createdRunnerNode?.executable && (
                  <RunnerInstall node={createdRunner.node} initial={createdRunnerNode?.lastSeenAt ? undefined : createdRunner} compact />
                )}
              </div>
            )
          ) : null}
        </>
      )}

      <OnboardingNav
        disabled={disabled}
        onBack={onBack}
        onSkip={summary.configured ? undefined : onContinue}
        next={{
          label: "下一步",
          disabled: !summary.configured,
          onClick: onContinue,
        }}
      />
    </div>
  );
}
