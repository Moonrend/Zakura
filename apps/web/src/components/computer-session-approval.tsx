"use client";

import { useEffect, useRef, useState } from "react";
import { api } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { apiErrorCode, apiErrorRuntime, computerErrorMessage } from "@/lib/session-resources";

type Runtime = {
  runtimeId: string;
  computerId: string;
  incarnation: string;
  createOperationId: string;
  state: string;
  executionAvailable: boolean;
};

const states: Record<string, string> = {
  pending_approval: "该电脑等待创建确认",
  creating: "该电脑正在创建",
  unknown: "创建结果待核实",
  expired: "该电脑的运行环境已结束",
  destroyed: "该电脑的运行环境已结束",
  failed: "该电脑的运行环境创建失败",
};

const ENDED = new Set(["expired", "destroyed", "failed"]);

// Chat-side counterpart of computer-runtime-controls. The full lifecycle lives on
// the settings page; here we only surface a session-scoped runtime that still
// needs an explicit approval, a reconcile of an uncertain create, or a
// replacement of an ended one. A creation is never retried implicitly: if the
// response is lost the user re-triggers it. A deleted or unusable computer is
// the resource notice's job (session-resource-notice), not this line's.
export function ComputerSessionApproval({ agentId, sessionId, spaceId }: { agentId: string; sessionId: string; spaceId: string }) {
  const [runtime, setRuntime] = useState<Runtime | null>(null);
  const [provider, setProvider] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const generation = useRef(0);
  const lock = useRef(false);

  const root = (computerId: string) => `/api/spaces/${encodeURIComponent(spaceId)}/computers/${encodeURIComponent(computerId)}/runtimes`;
  const path = (r: Runtime) => `${root(r.computerId)}/${encodeURIComponent(r.runtimeId)}`;
  // Reservation records intent only and is idempotent: retrying recovers the
  // same persisted operation (and settles an uncertain one by a read-only
  // lookup), so it is safe on every chat mount. An ended runtime comes back as
  // a coded error carrying that runtime.
  async function reserve(computerId: string): Promise<Runtime | null> {
    try {
      return await api<Runtime>(`${root(computerId)}?session=${encodeURIComponent(sessionId)}`, { method: "POST" });
    } catch (e) {
      if (apiErrorCode(e) === "computer_runtime_ended") return apiErrorRuntime<Runtime>(e);
      throw e;
    }
  }

  useEffect(() => {
    const current = ++generation.current;
    lock.current = false;
    setRuntime(null);
    setError("");
    void (async () => {
      try {
        const selection = await api<{
          computerId?: string | null;
          provider?: string | null;
          lifecycleAvailable?: boolean;
        }>(`/api/agents/${encodeURIComponent(agentId)}/cloud/sessions/${encodeURIComponent(sessionId)}/computer`, { cacheTtlMs: false });
        const computerId = selection.computerId ?? "";
        if (
          current !== generation.current ||
          !computerId ||
          computerId.startsWith("legacy:") ||
          selection.lifecycleAvailable === false ||
          selection.provider === "remote_agent" ||
          selection.provider === "server"
        ) {
          return;
        }
        const reserved = await reserve(computerId);
        if (current === generation.current) {
          setProvider(selection.provider ?? "");
          setRuntime(reserved);
        }
      } catch (e) {
        // Deleted, deleting and unusable computers are shown by the resource
        // notice above the composer; everything else stays one quiet line.
        const code = apiErrorCode(e);
        if (current !== generation.current || code === "computer_deleted" || code === "computer_deleting" || code === "computer_unavailable") return;
        setError(computerErrorMessage(e, "读取执行电脑创建状态失败"));
      }
    })();
    return () => { generation.current++; };
  }, [agentId, sessionId, spaceId]);

  async function act(action: "approve" | "reconcile" | "replace") {
    if (!runtime || lock.current) return;
    lock.current = true;
    setBusy(true);
    setError("");
    const current = generation.current;
    try {
      const suffix = action === "replace" ? `/replace?session=${encodeURIComponent(sessionId)}` : `/${action}`;
      const next = await api<Runtime>(`${path(runtime)}${suffix}`, {
        method: "POST",
        json: { incarnation: runtime.incarnation, createOperationId: runtime.createOperationId, confirm: action !== "reconcile" },
      });
      if (current === generation.current) setRuntime(next);
    } catch (e) {
      if (current !== generation.current) return;
      const code = apiErrorCode(e);
      const latest = apiErrorRuntime<Runtime>(e);
      if (code === "computer_state_changed") {
        // Another tab moved on: continue with whatever the slot holds now.
        try { setRuntime(await reserve(runtime.computerId)); } catch { setError(computerErrorMessage(e, "状态已在别处更新，请刷新")); }
        return;
      }
      if (latest) setRuntime(latest);
      // An uncertain outcome is already said by the state line itself.
      if (code !== "computer_creation_uncertain") {
        setError(computerErrorMessage(e, action === "approve" ? "确认创建失败" : action === "replace" ? "重新创建失败" : "核实创建结果失败"));
      }
    } finally {
      lock.current = false;
      if (current === generation.current) setBusy(false);
    }
  }

  // A temporary computer is created automatically on first use; asking would
  // only add a step.
  const visible = runtime && runtime.state in states && !(runtime.state === "pending_approval" && provider === "temporary");
  if (!visible && !error) return null;
  return <div className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1 text-caption text-muted-foreground">
    {visible && runtime ? <>
      <span>{states[runtime.state]}</span>
      {runtime.state === "pending_approval"
        ? <Button size="compact" variant="secondary" loading={busy} onClick={() => void act("approve")}>确认创建</Button>
        : ENDED.has(runtime.state)
          ? <Button size="compact" variant="secondary" loading={busy} onClick={() => void act("replace")}>重新创建</Button>
          : <Button size="compact" variant="secondary" loading={busy} onClick={() => void act("reconcile")}>核实创建结果</Button>}
    </> : null}
    {error ? <span role="alert" className="text-destructive">{error}</span> : null}
  </div>;
}
