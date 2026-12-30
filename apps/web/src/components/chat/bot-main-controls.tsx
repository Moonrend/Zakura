"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { ListChecks, Plus } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { chatDialogViewportClass } from "@/components/chat/dialog-viewport";
import {
  isActiveWork, listBotWork, readWorkDraft, submitBotWork, workDraftKey, writeWorkDraft,
  type BotWorkAction, type BotWorkTask, type WorkDraft,
} from "@/lib/bot-work";
import { cn } from "@/lib/utils";

const statusLabel: Record<BotWorkTask["status"], string> = {
  running: "执行中", completed: "已完成", failed: "失败", cancelled: "已取消", pending: "等待中",
};

export type BotMain = {
  sessionId: string;
  allowAttachments: boolean;
};

/**
 * Last task list seen per Bot main. A remount on switching back draws the same
 * count in its first frame; the poll then refreshes it.
 */
const taskCache = new Map<string, BotWorkTask[]>();

/** Mounted only on direct Bot mains, keyed by session so no old requests can update the new main. */
export function BotMainControls({
  main, agentId, viewer, target, setTarget,
}: {
  main: BotMain;
  agentId: string;
  viewer: string;
  /** null = closed, empty string = new task, otherwise a worker session ID */
  target: string | null;
  setTarget: (target: string | null) => void;
}) {
  const { sessionId } = main;
  const cacheKey = `${agentId}:${sessionId}`;
  const [tasks, setTasks] = useState<BotWorkTask[] | null>(() => taskCache.get(cacheKey) ?? null);
  useEffect(() => {
    if (tasks) taskCache.set(cacheKey, tasks);
  }, [cacheKey, tasks]);
  const [loadError, setLoadError] = useState("");
  const [submitError, setSubmitError] = useState("");
  const [busy, setBusy] = useState(false);
  const submitting = useRef(false);
  const [drafts, setDrafts] = useState<Record<string, WorkDraft>>({});
  const open = target !== null;
  const selected = tasks?.find((task) => task.id === target);
  const active = tasks?.filter(isActiveWork).length ?? 0;
  const draftKey = workDraftKey(viewer, agentId, sessionId, target ?? "");
  const draft = useMemo<WorkDraft>(
    () => drafts[draftKey] ?? (open ? readWorkDraft(draftKey) : { text: "" }),
    [drafts, draftKey, open],
  );
  function saveDraft(next: WorkDraft) {
    setDrafts((prev) => ({ ...prev, [draftKey]: next }));
    writeWorkDraft(draftKey, next);
  }

  useEffect(() => {
    if (busy) return;
    const controller = new AbortController();
    const { signal } = controller;
    let polling = false;
    async function refresh() {
      if (signal.aborted || document.hidden || polling || submitting.current) return;
      polling = true;
      try {
        const latest = await listBotWork(agentId, sessionId, AbortSignal.any([signal, AbortSignal.timeout(12000)]));
        if (signal.aborted || submitting.current) return;
        setTasks(latest);
        setLoadError("");
      } catch (err) {
        if (!signal.aborted) setLoadError(err instanceof Error ? err.message : String(err));
      } finally {
        polling = false;
      }
    }
    queueMicrotask(refresh);
    const timer = window.setInterval(refresh, open ? 4000 : 15000);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      controller.abort();
      window.clearInterval(timer);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [agentId, sessionId, open, busy]);

  async function submit(command: BotWorkAction) {
    if (submitting.current) return;
    const cancel = command.action === "cancel";
    // randomUUID is unavailable on non-HTTPS LAN deployments.
    const requestId = (!cancel && draft.requestId) || crypto.randomUUID?.() ||
      crypto.getRandomValues(new Uint32Array(4)).join("-");
    if (!cancel) saveDraft({ ...draft, requestId });
    submitting.current = true;
    setBusy(true);
    setSubmitError("");
    try {
      const task = await submitBotWork(agentId, sessionId, command, requestId);
      setTasks((prev) => [task, ...(prev ?? []).filter((item) => item.id !== task.id)]);
      if (!cancel) {
        setDrafts((prev) => ({ ...prev, [draftKey]: { text: "" } }));
        // A late completion must not clear newer text after leaving and reopening this main.
        if (readWorkDraft(draftKey).requestId === requestId) writeWorkDraft(draftKey, { text: "" });
      }
      setTarget(task.id);
    } catch (err) {
      setSubmitError(err instanceof Error ? err.message : String(err));
    } finally {
      submitting.current = false;
      setBusy(false);
    }
  }

  return (
    <div className="bot-main-controls">
      <Button
        type="button" variant="ghost" size="compact" leadingIcon={ListChecks}
        title="后台任务" aria-label={`后台任务，${active} 个进行中`}
        onClick={() => setTarget("")}
      >
        后台任务
        {/* Always laid out so the button keeps its width while the count is unknown or 0. */}
        <span aria-hidden={active === 0 || undefined} className={cn("ml-1.5 tabular-nums", active === 0 && "invisible")}>
          {active || 0}
        </span>
      </Button>
      <Dialog open={open} onOpenChange={(value) => {
        if (!value && !busy) { setTarget(null); setSubmitError(""); }
      }}>
        <DialogContent size="lg" className={cn("bot-work flex flex-col gap-4 overflow-y-auto overscroll-contain", chatDialogViewportClass)}>
          <DialogHeader className="mb-0 pr-7">
            <DialogTitle>后台任务</DialogTitle>
            <DialogDescription>
              任务在后台执行，结果会发回此对话。
            </DialogDescription>
          </DialogHeader>
          {loadError && <p role="alert" className="text-destructive">加载任务失败，将自动重试：{loadError}</p>}
          {!tasks && !loadError && <p role="status">正在加载任务…</p>}
          {tasks?.length === 0 && !loadError && !target && (
            <p className="text-muted-foreground">这个会话还没有后台任务。</p>
          )}
          {tasks && tasks.length > 0 && (
            <div className="bot-work-list max-h-44 shrink-0 space-y-1 overflow-y-auto overscroll-contain rounded-xl bg-surface-2 p-1" aria-label="任务列表">
              {tasks.map((task) => (
                <button
                  key={task.id} data-status={task.status} type="button" disabled={busy} aria-pressed={task.id === target}
                  onClick={() => { setTarget(task.id); setSubmitError(""); }}
                  className={cn("flex w-full items-center gap-2 min-h-10 rounded-lg px-2 py-2 text-left transition-colors hover:bg-hover focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring active:bg-selected", task.id === target && "bg-selected")}
                >
                  <span className="min-w-0 flex-1 line-clamp-2 text-pretty" title={task.title || task.id}>{task.title || task.id}</span>
                  <span className="shrink-0 text-xs text-muted-foreground">
                    {statusLabel[task.status]}{task.queued > 0 && ` · 排队 ${task.queued}`}
                  </span>
                </button>
              ))}
            </div>
          )}
          <div className="flex items-start justify-between gap-2 pt-1">
            <h3 className="min-w-0 text-base font-semibold text-pretty">{target ? selected?.title || "任务详情" : "新建任务"}</h3>
            {target && <Button type="button" size="compact" variant="secondary" leadingIcon={Plus} disabled={busy} onClick={() => { setTarget(""); setSubmitError(""); }}>新建任务</Button>}
          </div>
          {target && tasks && !selected && <p className="text-muted-foreground">最近的任务中未找到此任务，可在主会话查看原始结果。</p>}
          {selected && (
            <div className="space-y-2">
              <p role="status" className="text-xs text-muted-foreground">
                <strong data-status={selected.status}>{statusLabel[selected.status]}</strong>
                {selected.queued > 0 && `，排队 ${selected.queued} 条`}
                <time className="ml-2 inline-block" dateTime={selected.updatedAt}>{new Date(selected.updatedAt).toLocaleString()}</time>
              </p>
              {selected.result && <p tabIndex={0} className="max-h-40 overflow-auto whitespace-pre-wrap leading-relaxed">{selected.result}</p>}
              <details className="break-all text-xs text-muted-foreground">
                <summary className="cursor-pointer">追踪任务</summary>
                <p>任务 ID：{selected.id}</p>
                {selected.runId && <p>运行 ID：{selected.runId}</p>}
              </details>
            </div>
          )}
          {(!target || selected) && (
            <form className="space-y-2" aria-busy={busy} onSubmit={(event) => {
              event.preventDefault();
              const content = draft.text.trim();
              if (content) void submit(target ? { action: "followup", taskId: target, content } : { action: "start", content });
            }}>
              <label className="block text-sm font-medium">
                {target ? "追问或补充要求" : "任务内容"}
                <textarea
                  rows={3} disabled={busy} value={draft.text} onChange={(event) => saveDraft({ text: event.target.value })}
                  placeholder={target ? "补充要求或继续此任务…" : "描述要交给 Bot 的任务…"}
                  className="mt-2 block w-full resize-y rounded-lg border bg-background p-3 text-base font-normal md:text-sm"
                />
              </label>
              {submitError && <p role="alert" className="text-destructive">操作失败：{submitError}</p>}
              <div className="flex justify-end gap-2">
                {selected && isActiveWork(selected) && (
                  <Button type="button" variant="ghost" disabled={busy} onClick={() => void submit({ action: "cancel", taskId: selected.id })}>取消任务</Button>
                )}
                <Button type="submit" variant="primary" loading={busy} disabled={!draft.text.trim()}>
                  {target ? "发送追问" : "开始任务"}
                </Button>
              </div>
            </form>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}
