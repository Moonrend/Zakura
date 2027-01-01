"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import { useMe } from "@/components/me-context";
import { RunnerInstallPanel } from "@/components/runner-install-panel";
import {
  RunnerError, isSharedRunner, runnerAddresses, runnerDescription, runnerStatus, runnerSystem,
  useCachedImageUpdates, useCanManageRunners, useRunnerEvents, useVisiblePolling,
} from "@/components/runner-page";
import { DeviceUpdateRow } from "@/components/runner-updates";
import { PageHeader, PageShell, SettingsRow, SettingsSection, switchLabelHidden } from "@/components/settings-shell";
import { DirectComputerAccess } from "@/components/direct-computer-access";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import { Switch } from "@/components/ui/switch";
import { ApiError } from "@/lib/api";
import { runnerNeedsReinstall } from "@/lib/runner-updates";
import {
  deleteRuntimeNode, devRunnerReissueRevision, fetchRunnerInstall, listRuntimeNodes, patchRuntimeNode, pickInstallPackage,
  reissueRunnerInstall, runnerErrorMessage,
  type RunnerInstallBundle, type RuntimeNode,
} from "@/lib/runners";

const back = { href: "/dashboard/runners", label: "设备" };

/** The device page: overview, updates, install (when it isn't connected) and management. */
export function RunnerDetails({ id }: { id: string }) {
  const [nodes, setNodes] = useState<RuntimeNode[] | null>(null);
  const [error, setError] = useState("");
  const load = useCallback(async () => {
    try {
      setNodes(await listRuntimeNodes());
      setError("");
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    }
  }, []);
  useEffect(() => { void load(); }, [load]);
  useRunnerEvents(load);
  useVisiblePolling(load);

  const node = nodes?.find((row) => row.id === id);
  if (!node) {
    return (
      <PageShell width="narrow">
        <PageHeader back={back} title={nodes ? "找不到设备" : "设备"} />
        {nodes || error
          ? <RunnerError error={error || "设备已删除或你没有访问权限。"} retry={load} />
          : <PageLoading />}
      </PageShell>
    );
  }
  return <DevicePage key={node.id} node={node} reload={load} />;
}

function DevicePage({ node, reload }: { node: RuntimeNode; reload: () => Promise<void> }) {
  const { isPlatformAdmin } = useMe();
  const canManage = useCanManageRunners();
  const updates = useCachedImageUpdates();
  const shared = isSharedRunner(node);
  const editable = canManage && !shared && node.kind !== "local";
  const online = node.status === "online";
  const reinstall = runnerNeedsReinstall(node);
  const canInstall = editable || (isPlatformAdmin && shared && node.kind !== "local");
  const addresses = runnerAddresses(node);
  const showUpdates = node.kind !== "local" && !reinstall;
  const [changingPolicy, setChangingPolicy] = useState(false);
  async function toggleUpdates(autoUpdate: boolean) {
    setChangingPolicy(true);
    try {
      await patchRuntimeNode(node.id, { autoUpdate });
      await reload();
    } catch (err) {
      toast.error(runnerErrorMessage(err, "未能保存自动更新设置。"));
    } finally {
      setChangingPolicy(false);
    }
  }

  return (
    <PageShell width="narrow">
      <PageHeader back={back} title={node.name} description={runnerDescription(node) || undefined} />
      <SettingsSection title="概况">
        <SettingsRow label="状态">
          <span className="text-body text-muted-foreground">{runnerStatus(node)}</span>
        </SettingsRow>
        <SettingsRow label="系统">
          <span className="text-body text-muted-foreground">{runnerSystem(node) || "未知"}</span>
        </SettingsRow>
        <SettingsRow label="地址">
          <span className="text-body text-muted-foreground tabular-nums wrap-anywhere">{addresses.join("，") || "未知"}</span>
        </SettingsRow>
        <SettingsRow label="版本">
          <span className="text-body text-muted-foreground tabular-nums">{node.agentVersion || "未知"}</span>
        </SettingsRow>
        {node.kind === "computer" && online && node.hostInfo?.platform === "darwin" && (
          <SettingsRow label="Mac 桌面控制" description={node.capabilities.hostDesktop === true ? "直连会共享主屏幕，并允许操作键鼠。可在 Mac 的隐私与安全性中撤销授权。" : "文件和终端可独立使用。桌面控制需要本机同意、屏幕录制和辅助功能权限。"}>
            <span className="text-body text-muted-foreground">{node.capabilities.hostDesktop === true ? "已授权" : "未开启"}</span>
          </SettingsRow>
        )}
      </SettingsSection>

      {!shared && node.kind === "computer" && <DirectComputerAccess nodeId={node.id} />}

      {showUpdates && (
        <SettingsSection title="更新">
          {editable && isPlatformAdmin && node.autoUpdate !== undefined && (
            <SettingsRow label="自动更新代理" description={node.capabilities.nativeMenu && node.capabilities.autoUpdate === false
              ? "这台 Mac 已暂停更新。请在菜单栏的 Zakura Runner 中恢复。"
              : "云端在设备上线时和每隔 15 分钟检查新版本。安装时会短暂断开连接。"}>
              <Switch className={switchLabelHidden} label="自动更新代理" checked={node.autoUpdate} disabled={changingPolicy} onToggle={() => void toggleUpdates(!node.autoUpdate)} />
            </SettingsRow>
          )}
          {node.kind === "server" && updates.error && !updates.checks ? (
            <SettingsRow label="更新">
              <RunnerError error={updates.error} retry={updates.reload} />
            </SettingsRow>
          ) : (
            <DeviceUpdateRow node={node} admin={isPlatformAdmin === true} check={updates.checks?.get(node.id)}
              loaded={!!updates.checks} replaceCheck={updates.replace} />
          )}
        </SettingsSection>
      )}

      {canInstall && (reinstall || (!online && !node.executable)) && (
        <SettingsSection title={reinstall ? "重新安装代理" : node.lastSeenAt ? "重新连接" : "安装"}>
          <RunnerInstall node={node} onChanged={reload} />
        </SettingsSection>
      )}

      {editable && <ManageSection node={node} reload={reload} />}
    </PageShell>
  );
}

function ManageSection({ node, reload }: { node: RuntimeNode; reload: () => Promise<void> }) {
  const router = useRouter();
  const { confirm } = useConfirmDialog();
  const [name, setName] = useState(node.name);
  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [renameError, setRenameError] = useState("");
  const [deleteError, setDeleteError] = useState("");
  const changed = name.trim() !== "" && name.trim() !== node.name;

  async function rename() {
    if (!changed || saving) return;
    setSaving(true);
    setRenameError("");
    try {
      await patchRuntimeNode(node.id, { name: name.trim() });
      await reload();
    } catch (err) {
      setRenameError(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  async function remove() {
    if (deleting || !await confirm({
      title: `删除「${node.name}」？`,
      description: node.kind === "computer" ? "所有空间都会断开这台电脑，使用它的对话将改回服务器电脑。本机文件会保留。" : "请先迁移或删除工作区。删除设备会撤销连接、停止同步清理任务，保留盘将无法用于重建。远端文件和容器会保留。",
      confirmLabel: "删除设备",
    })) return;
    setDeleting(true);
    setDeleteError("");
    try {
      await deleteRuntimeNode(node.id);
      toast.success("已删除");
      router.push("/dashboard/runners");
    } catch (err) {
      setDeleteError(runnerErrorMessage(err, "删除设备失败，请稍后重试。"));
      setDeleting(false);
    }
  }

  return (
    <SettingsSection title="管理">
      <SettingsRow label="名称" description={renameError
        ? <span role="alert" className="text-destructive">{renameError}</span>
        : "在设备列表和创建工作区时显示。"} htmlFor="runner-name">
        <form className="flex min-w-0 items-center gap-2" onSubmit={(event) => { event.preventDefault(); void rename(); }}>
          <Input id="runner-name" size="compact" required value={name} className="w-56 max-w-full"
            onChange={(event) => setName(event.target.value)} />
          <Button type="submit" variant="secondary" size="compact" loading={saving} disabled={!changed}>保存</Button>
        </form>
      </SettingsRow>
      <SettingsRow label="删除设备" description={deleteError
        ? <span role="alert" className="text-destructive">{deleteError}</span>
        : "撤销这台设备的连接。远端文件和容器会保留。"}>
        <Button variant="destructive" size="compact" loading={deleting} onClick={() => void remove()}>删除设备</Button>
      </SettingsRow>
    </SettingsSection>
  );
}

type InstallState =
  | { kind: "loading" }
  | { kind: "reconnect"; revision: string }
  | { kind: "error"; message: string; retry: boolean }
  | { kind: "ready"; bundle: RunnerInstallBundle };

/** The install command for a device, with the Tailscale choice when the mesh can provide it. */
export function RunnerInstall({ node, initial, mesh, onChanged }: {
  node: RuntimeNode;
  initial?: RunnerInstallBundle;
  mesh?: boolean;
  onChanged?: () => Promise<void>;
  /** @deprecated The install block has one layout. */
  compact?: boolean;
}) {
  const { confirm } = useConfirmDialog();
  const [state, setState] = useState<InstallState>(initial ? { kind: "ready", bundle: initial } : { kind: "loading" });
  const [tailscale, setTailscale] = useState(mesh ?? Boolean(node.labels?.enableTailscale));
  const pending = useRef(false);
  const request = useCallback(async (revision?: string) => {
    if (pending.current) return;
    pending.current = true;
    setState({ kind: "loading" });
    try {
      const bundle = revision ? await reissueRunnerInstall(node.id, revision) : await fetchRunnerInstall(node.id);
      if (bundle.node?.id !== node.id || !bundle.install) throw new Error("Invalid install response");
      setState({ kind: "ready", bundle });
    } catch (err) {
      const failure = err instanceof ApiError ? err : null;
      const code = failure?.body.code;
      const current = devRunnerReissueRevision(err);
      if (current) {
        setState({ kind: "reconnect", revision: current });
      } else if (failure?.status === 403 || failure?.status === 404) {
        const message = code === "permission_denied" ? failure.message : code === "runner_install_disabled" ? "此设备已禁用或凭据已撤销，请联系管理员。" :
          code === "runner_install_managed" ? "请通过原 Compose 部署重新连接此设备。" : "设备不存在或无权管理此设备。";
        setState({ kind: "error", message, retry: false });
      } else {
        if (code === "runner_install_changed") void onChanged?.();
        const message = code === "runner_install_unconfigured" || code === "runner_install_dev_reconnect" ? runnerErrorMessage(failure) :
          failure?.status === 409 ? "设备连接状态已变化，请刷新后查看最新命令。" :
          revision ? "未能确认新命令是否生成，请重试获取当前命令。" :
          "未能获取安装命令，请检查网络后重试。";
        setState({ kind: "error", message, retry: true });
      }
    } finally {
      pending.current = false;
    }
  }, [node.id, onChanged]);
  const load = useCallback(() => { void request(); }, [request]);
  useEffect(() => { if (!initial) load(); }, [initial, load]);
  const expires = state.kind === "ready" ? state.bundle.install.installExpires : undefined;
  useEffect(() => {
    if (!expires) return;
    const remaining = expires * 1000 - Date.now();
    if (remaining <= 0) {
      // Avoid a read loop if the browser clock is ahead of the server.
      setState({ kind: "error", message: "命令已过期，请核对系统时间后重新获取。", retry: true });
      return;
    }
    const timer = window.setTimeout(load, remaining);
    return () => window.clearTimeout(timer);
  }, [expires, load]);
  if (state.kind === "loading") return <div className="min-h-24"><PageLoading /></div>;
  if (state.kind === "reconnect") {
    const regenerate = async () => {
      if (!await confirm({
        title: `为「${node.name}」生成新启动命令？`,
        description: "原命令会立即失效。请在原设备上运行新命令，已有工作区和设备绑定会保留。",
        confirmLabel: "生成新命令",
      })) return;
      await request(state.revision);
    };
    return <div className="flex flex-wrap items-center gap-3 text-body">
      <p className="min-w-0 flex-1 basis-64 text-muted-foreground">请在本机用原命令重新启动代理。如果找不到原命令，可以生成新命令。</p>
      <Button variant="secondary" size="compact" onClick={() => void regenerate()}>生成新启动命令</Button>
    </div>;
  }
  if (state.kind === "error") {
    return state.retry
      ? <RunnerError error={state.message} retry={load} />
      : <p role="alert" className="text-body text-destructive">{state.message}</p>;
  }
  const { bundle } = state;
  const install = pickInstallPackage(bundle, tailscale);
  return (
    <div className="flex min-w-0 flex-col gap-3">
      {bundle.installTailscale && (
        <Switch label="使用 Tailscale 组网" checked={tailscale} onToggle={() => setTailscale(!tailscale)} />
      )}
      {tailscale && !bundle.installTailscale && (
        <p role="status" className="text-caption text-muted-foreground">Tailscale 不可用，以下命令将直接连接服务器。</p>
      )}
      <RunnerInstallPanel key={String(tailscale)} install={install} />
    </div>
  );
}
