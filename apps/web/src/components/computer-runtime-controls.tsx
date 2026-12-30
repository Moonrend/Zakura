"use client";

import { usePermissions } from "@/hooks/use-permissions";
import { useRef, useState } from "react";
import { Terminal } from "lucide-react";
import { api } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { WorkspaceTerminalDialog } from "@/components/workspace-terminal-dialog";
import { apiErrorCode, apiErrorRuntime, computerErrorMessage } from "@/lib/session-resources";

// Providers whose transport actually attaches an interactive shell, mirroring
// the backend capability grants.
const TERMINAL_PROVIDERS = new Set(["server", "temporary", "remote_agent", "ssh", "railway"]);

type Runtime = {
  runtimeId: string;
  computerId: string;
  incarnation: string;
  createOperationId: string;
  state: string;
  executionAvailable: boolean;
  manifest?: { id?: string; preview?: string; claim?: string; deadline?: string };
};
const states: Record<string, string> = {
  pending_approval: "等待创建确认", creating: "创建中", ready: "环境已创建",
  unknown: "创建结果待核实", disconnected: "已断开", stopping: "停止中",
  expired: "已过期", destroyed: "已销毁", failed: "失败",
};

// Remaining lease from the provider's deadline string. A missing or unparseable
// value is hidden rather than guessed at.
function remainingLabel(deadline: string): string {
  const at = Date.parse(deadline);
  if (Number.isNaN(at)) return "";
  const minutes = Math.round((at - Date.now()) / 60000);
  if (minutes <= 0) return "已到期";
  if (minutes < 60) return `剩余 ${minutes} 分钟`;
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return rest > 0 ? `剩余 ${hours} 小时 ${rest} 分钟` : `剩余 ${hours} 小时`;
}

// Mounted with the full space/computer key. Never transfer an operation or
// incarnation to another card; mutations are only triggered by explicit clicks.
export function ComputerRuntimeControls({ base, name, provider = "server" }: { base: string; name: string; provider?: string }) {
  const canManage = usePermissions().can("computers.manage");
  const [runtime, setRuntime] = useState<Runtime | null>(null);
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState(false);
  const [terminalOpen, setTerminalOpen] = useState(false);
  const [error, setError] = useState("");
  const [uncertain, setUncertain] = useState(false);
  const lock = useRef(false);
  const root = `${base}/runtimes`;
  const path = (r: Runtime) => `${root}/${encodeURIComponent(r.runtimeId)}`;
  async function read(r: Runtime) {
    const result = await api<Runtime>(`${path(r)}?incarnation=${encodeURIComponent(r.incarnation)}`, { cacheTtlMs: false });
    setRuntime(result);
    setUncertain(false);
    return result;
  }
  async function act(action: "reserve" | "refresh" | "approve" | "reconcile" | "replace") {
    if (lock.current) return;
    lock.current = true;
    setBusy(true);
    setError("");
    try {
      if (action === "reserve") {
        // Intent only: retrying recovers the same persisted operation. An ended
        // runtime comes back as a coded error carrying it, to be replaced.
        try {
          setRuntime(await api<Runtime>(root, { method: "POST" }));
        } catch (e) {
          const ended = apiErrorCode(e) === "computer_runtime_ended" ? apiErrorRuntime<Runtime>(e) : null;
          if (!ended) throw e;
          setRuntime(ended);
        }
      } else if (runtime) {
        if (action === "refresh") await read(runtime);
        else {
          setConfirm(false);
          // If the response is lost, disable approval until a read succeeds.
          setUncertain(true);
          setRuntime(await api<Runtime>(`${path(runtime)}/${action}`, {
            method: "POST", json: { incarnation: runtime.incarnation, createOperationId: runtime.createOperationId, confirm: action === "approve" || action === "replace" },
          }));
          setUncertain(false);
        }
      }
    } catch (e) {
      const code = apiErrorCode(e);
      const latest = apiErrorRuntime<Runtime>(e);
      // The state line already says an outcome is uncertain or changed.
      if (code !== "computer_creation_uncertain" && code !== "computer_state_changed") setError(computerErrorMessage(e, "运行环境操作失败"));
      if (latest) {
        setRuntime(latest);
        setUncertain(false);
      } else if (runtime && (action === "approve" || action === "reconcile" || action === "replace")) {
        // Read-only recovery; never silently resend a creation request.
        try { await read(runtime); } catch { setUncertain(true); }
      }
    } finally { lock.current = false; setBusy(false); }
  }
  const manifest = runtime?.manifest;
  const deadline = manifest?.deadline ? remainingLabel(manifest.deadline) : "";
  const terminal = runtime?.state === "ready" && TERMINAL_PROVIDERS.has(provider);
  // Sits on the control side of a SettingsRow: status text, then the buttons.
  return <div className="flex min-w-0 max-w-full flex-wrap items-center justify-end gap-x-3 gap-y-2">
    {runtime ? <span role="status" className="text-caption text-muted-foreground">{uncertain ? "状态未确认，请刷新" : states[runtime.state] ?? "状态待确认"}{!runtime.executionAvailable ? "，执行通道尚未接通" : ""}</span> : null}
    {manifest && (manifest.preview || manifest.claim || deadline) ? <span className="flex flex-wrap items-center gap-x-3 gap-y-1 text-caption text-muted-foreground">
      {manifest.preview && <a href={manifest.preview} target="_blank" rel="noopener noreferrer" className="rounded-[2px] text-foreground underline underline-offset-2">预览</a>}
      {manifest.claim && <a href={manifest.claim} target="_blank" rel="noopener noreferrer" className="rounded-[2px] text-foreground underline underline-offset-2">认领</a>}
      {deadline && <span>{deadline}</span>}
    </span> : null}
    <span className="flex flex-wrap items-center gap-2">
      {!runtime ? <Button size="compact" variant="secondary" loading={busy} onClick={() => void act("reserve")}>查看运行环境</Button> : <>
        <Button size="compact" variant="ghost" disabled={busy} onClick={() => void act("refresh")}>刷新状态</Button>
        {runtime.state === "pending_approval" && !uncertain && <Button size="compact" variant="secondary" disabled={busy || !canManage} onClick={() => setConfirm(true)}>创建运行环境</Button>}
        {["unknown", "creating"].includes(runtime.state) && <Button size="compact" variant="secondary" disabled={busy || !canManage} onClick={() => void act("reconcile")}>核实创建结果</Button>}
        {["expired", "destroyed", "failed"].includes(runtime.state) && <Button size="compact" variant="secondary" disabled={busy || !canManage} onClick={() => void act("replace")}>重新创建</Button>}
        {terminal && <Button size="compact" variant="secondary" leadingIcon={Terminal} onClick={() => setTerminalOpen(true)}>打开终端</Button>}
      </>}
    </span>
    {error ? <p role="alert" className="w-full text-right text-caption text-destructive wrap-anywhere">{error}</p> : null}
    <Dialog open={confirm} onOpenChange={value => { if (!busy) setConfirm(value); }}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>创建 {name} 的运行环境？</DialogTitle>
          <DialogDescription>{provider === "railway" || provider === "e2b" ? "将在云服务中创建环境，可能产生费用。" : "将连接这台电脑并准备执行环境。"}</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="secondary" disabled={busy} onClick={() => setConfirm(false)}>取消</Button>
          <Button loading={busy} disabled={uncertain || runtime?.state !== "pending_approval"} onClick={() => void act("approve")}>创建运行环境</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
    <WorkspaceTerminalDialog
      open={terminalOpen}
      ticketPath={`${base}/terminal-ticket`}
      onOpenChange={setTerminalOpen}
    />
  </div>;
}
