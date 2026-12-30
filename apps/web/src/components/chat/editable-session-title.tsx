"use client";

import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { toast } from "sonner";
import { Tooltip } from "@/components/ui/tooltip";
import { cn } from "@/lib/utils";

export type RenameTarget = { agentId: string; sessionId: string };

/**
 * The chat header's conversation title, renamed in place: click (or Enter / F2
 * on the focused title) turns it into an input of the same size, Enter or blur
 * saves, Esc cancels. The edit always belongs to the conversation it started
 * on: switching away saves it for that conversation, and a title that changes
 * remotely meanwhile never overwrites the input.
 */
export function EditableSessionTitle({
  title,
  isDefaultTitle,
  target,
  canRename,
  onRename,
  children,
}: {
  /** Displayed title (displaySessionTitle). */
  title: string;
  /** The stored title is a default (shown as 新对话): the input starts empty. */
  isDefaultTitle: boolean;
  /** The conversation on screen; null while it can't be identified. */
  target: RenameTarget | null;
  canRename: boolean;
  /** The shared rename path: optimistic, rejects (after rolling back) on failure. */
  onRename: (target: RenameTarget, title: string) => Promise<void>;
  /** The title as shown when not editing (the crossfading text). */
  children: ReactNode;
}) {
  const [edit, setEdit] = useState<{ target: RenameTarget; draft: string; initial: string } | null>(null);
  const [saving, setSaving] = useState<{ target: RenameTarget; title: string } | null>(null);
  const [error, setError] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const cancelled = useRef(false);
  const targetKey = target ? `${target.agentId}\u0000${target.sessionId}` : "";
  const keyOf = (t: RenameTarget) => `${t.agentId}\u0000${t.sessionId}`;
  // Editing shows only on the conversation it started on.
  const editing = edit && keyOf(edit.target) === targetKey ? edit : null;

  const targetKeyRef = useRef(targetKey);
  targetKeyRef.current = targetKey;
  const commit = (current: NonNullable<typeof edit>, refocus: boolean) => {
    setEdit(null);
    const next = current.draft.trim();
    if (!next || next === current.initial) return;
    setSaving({ target: current.target, title: next });
    setError("");
    onRename(current.target, next)
      .catch((err: unknown) => {
        const message = err instanceof Error ? err.message : String(err);
        if (keyOf(current.target) === targetKeyRef.current) setError(message || "重命名失败");
        else toast.error(`重命名失败：${message}`);
      })
      .finally(() => setSaving((s) => (s && keyOf(s.target) === keyOf(current.target) ? null : s)));
    if (refocus) requestAnimationFrame(() => buttonRef.current?.focus());
  };

  // Switched away while editing: save for the original conversation (or drop
  // an unchanged edit); never carry the input over to the new one.
  useEffect(() => {
    if (edit && keyOf(edit.target) !== targetKey) commit(edit, false);
    setError("");
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [targetKey]);

  useEffect(() => {
    if (!error) return;
    const timer = window.setTimeout(() => setError(""), 4000);
    return () => window.clearTimeout(timer);
  }, [error]);

  useLayoutEffect(() => {
    if (!editing) return;
    const input = inputRef.current;
    if (!input || document.activeElement === input) return;
    input.focus();
    input.select();
  }, [editing]);

  const start = () => {
    if (!canRename || !target) return;
    cancelled.current = false;
    const initial = isDefaultTitle ? "" : title;
    setError("");
    setEdit({ target, draft: initial, initial });
  };

  if (editing) {
    return (
      <span className="grid min-w-0 max-w-full px-2 text-sm font-normal">
        {/* Invisible sizer: the input is exactly as wide as its text, so the header doesn't reflow. */}
        <span aria-hidden className="invisible col-start-1 row-start-1 min-w-[4em] truncate whitespace-pre">
          {editing.draft || "新对话"}
        </span>
        <input
          ref={inputRef}
          aria-label="重命名对话"
          value={editing.draft}
          placeholder="新对话"
          maxLength={200}
          onChange={(e) => {
            const draft = e.target.value;
            setEdit((prev) => (prev ? { ...prev, draft } : prev));
          }}
          onKeyDown={(e) => {
            if (e.nativeEvent.isComposing || e.keyCode === 229) return;
            if (e.key === "Enter") {
              e.preventDefault();
              commit(editing, true);
            } else if (e.key === "Escape") {
              e.preventDefault();
              e.stopPropagation();
              cancelled.current = true;
              setEdit(null);
              requestAnimationFrame(() => buttonRef.current?.focus());
            }
          }}
          onBlur={() => {
            if (cancelled.current) return;
            commit(editing, false);
          }}
          className="col-start-1 row-start-1 min-w-0 rounded-[4px] bg-hover px-0 text-sm leading-5 font-normal text-foreground outline-none placeholder:text-muted-foreground"
        />
      </span>
    );
  }

  const shownWhileSaving = saving && keyOf(saving.target) === targetKey ? saving.title : null;
  const titleNode = shownWhileSaving ? <span className="min-w-0 truncate">{shownWhileSaving}</span> : children;

  if (!canRename || !target) {
    return (
      <h1 className="grid min-w-0 px-2 text-sm font-normal" title={title}>
        {titleNode}
      </h1>
    );
  }

  return (
    <h1 className="flex min-w-0 items-center gap-2 text-sm font-normal">
      <Tooltip content="重命名">
        <button
          ref={buttonRef}
          type="button"
          aria-label="重命名对话"
          aria-busy={shownWhileSaving ? true : undefined}
          title={title}
          onClick={start}
          onKeyDown={(e) => {
            if (e.key === "F2") {
              e.preventDefault();
              start();
            }
          }}
          className="grid min-w-0 cursor-text rounded-[4px] px-2 text-left hover:bg-hover focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-[color:var(--focus-ring,#6B97FF)]"
        >
          {titleNode}
        </button>
      </Tooltip>
      {error ? (
        <span role="alert" title={error} className="shrink-0 text-caption text-destructive">
          重命名失败
        </span>
      ) : null}
    </h1>
  );
}
