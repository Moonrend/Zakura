"use client";

import { useEffect, useState } from "react";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import type { TimelineItem } from "@/lib/cloud-agent";

function remainingLabel(expiresAt?: string | null): string | null {
  if (!expiresAt) return null;
  const ms = new Date(expiresAt).getTime() - Date.now();
  if (!Number.isFinite(ms) || ms <= 0) return "即将超时";
  const sec = Math.ceil(ms / 1000);
  if (sec < 60) return `${sec} 秒后超时`;
  const min = Math.ceil(sec / 60);
  return `${min} 分钟后超时`;
}

type AskUserOption = { id: string; label: string; description?: string };

/** 单选项：FF RadioItem 不支持描述行，这里保留「标签 + 描述」两行布局。 */
function SingleChoice({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: AskUserOption[];
  value: string;
  onChange: (value: string) => void;
}) {
  const selectedIndex = options.findIndex((opt) => opt.id === value);
  return (
    <div
      role="radiogroup"
      aria-label={label}
      className="flex flex-col gap-1"
      onKeyDown={(e) => {
        const keys = ["ArrowDown", "ArrowUp", "ArrowRight", "ArrowLeft", "Home", "End"];
        if (!keys.includes(e.key) || options.length === 0) return;
        e.preventDefault();
        const current = Math.max(selectedIndex, 0);
        let next = current;
        if (e.key === "Home") next = 0;
        else if (e.key === "End") next = options.length - 1;
        else if (e.key === "ArrowDown" || e.key === "ArrowRight") next = (current + 1) % options.length;
        else next = (current - 1 + options.length) % options.length;
        const opt = options[next];
        if (!opt) return;
        onChange(opt.id);
        const rows = e.currentTarget.querySelectorAll<HTMLElement>("[role=radio]");
        rows[next]?.focus();
      }}
    >
      {options.map((opt, i) => {
        const on = opt.id === value;
        return (
          <div
            key={opt.id}
            role="radio"
            aria-checked={on}
            aria-label={opt.label}
            tabIndex={on || (selectedIndex < 0 && i === 0) ? 0 : -1}
            onClick={() => onChange(opt.id)}
            onKeyDown={(e) => {
              if (e.key === " " || e.key === "Enter") {
                e.preventDefault();
                onChange(opt.id);
              }
            }}
            className={cn(
              "flex min-h-10 cursor-pointer items-start gap-2.5 rounded-lg px-3 py-2 text-left text-sm leading-5 outline-none transition-colors duration-150 ease-fluid focus-visible:ring-1 focus-visible:ring-[color:var(--focus-ring,#6B97FF)]",
              on ? "bg-muted font-medium" : "font-normal text-muted-foreground hover:bg-muted/50",
            )}
          >
            <span
              aria-hidden
              className={cn(
                "mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border-[1.5px] transition-[border-color] duration-80",
                on ? "border-foreground" : "border-border",
              )}
            >
              <span className={cn("size-2 rounded-full bg-foreground", on ? "opacity-100" : "opacity-0")} />
            </span>
            <span className="min-w-0 flex-1">
              {opt.label}
              {opt.description ? (
                <span className="mt-0.5 block text-xs font-normal text-muted-foreground">
                  {opt.description}
                </span>
              ) : null}
            </span>
          </div>
        );
      })}
    </div>
  );
}

export function AskUserCard({
  item,
  onResolve,
}: {
  item: Extract<TimelineItem, { kind: "ask_user" }>;
  onResolve?: (input: {
    requestId: string;
    cancelled?: boolean;
    selected?: string[];
    text?: string;
  }) => void;
}) {
  const [selected, setSelected] = useState<string[]>(item.defaultOptionIds ?? []);
  const [text, setText] = useState("");
  const [tick, setTick] = useState(0);
  const options = item.options ?? [];
  const single = !item.allowMultiple;

  useEffect(() => {
    if (!item.expiresAt || item.resolved) return;
    const id = window.setInterval(() => setTick((n) => n + 1), 1000);
    return () => window.clearInterval(id);
  }, [item.expiresAt, item.resolved]);

  const timeoutHint = remainingLabel(item.expiresAt);
  void tick;

  const resolvedText =
    item.resolved?.status === "cancelled"
      ? "已取消"
      : item.resolved?.status === "timeout"
        ? item.resolved.selected?.length
          ? "超时 · 已用默认项"
          : "超时 · 未选择"
        : item.resolved?.status === "skipped"
          ? "已跳过"
          : item.secret
            ? "已提交（已掩码）"
            : "已回答";

  return (
    <div className="task-question my-4 max-w-lg space-y-3 border-y py-4 text-sm">
      <div className="text-base font-semibold text-foreground">{item.question}</div>
      {item.mode === "async" && !item.resolved ? (
        <div className="text-xs text-muted-foreground">等待回复时，Agent 会继续处理其他工作。</div>
      ) : null}
      {timeoutHint && !item.resolved ? (
        <div className="text-xs text-muted-foreground">
          {timeoutHint}
          {item.timeoutAction === "default" ? " · 将采用默认项" : " · 将自动跳过"}
        </div>
      ) : null}

      {item.resolved ? (
        <div role="status" className="text-sm text-muted-foreground">
          {resolvedText}
          {!item.secret && item.resolved.selected?.length
            ? ` · ${item.resolved.selected
                .map((id) => options.find((o) => o.id === id)?.label ?? id)
                .join("、")}`
            : ""}
        </div>
      ) : (
        <>
          {options.length > 0 && single ? (
            <SingleChoice
              label={item.question}
              options={options}
              value={selected[0] ?? ""}
              onChange={(v) => setSelected(v ? [v] : [])}
            />
          ) : null}
          {options.length > 0 && item.allowMultiple ? (
            <div role="group" aria-label={item.question} className="flex flex-col gap-1">
              {options.map((opt) => {
                const on = selected.includes(opt.id);
                return (
                  <Label
                    key={opt.id}
                    className={cn(
                      "min-h-10 cursor-pointer justify-between rounded-lg px-3 py-2 text-left text-sm leading-5 transition-colors duration-150 ease-fluid",
                      on ? "bg-muted font-medium" : "font-normal text-muted-foreground hover:bg-muted/50",
                    )}
                  >
                    <span className="min-w-0">
                      {opt.label}
                      {opt.description ? (
                        <span className="mt-0.5 block text-xs font-normal text-muted-foreground">
                          {opt.description}
                        </span>
                      ) : null}
                    </span>
                    <Checkbox
                      checked={on}
                      onCheckedChange={(checked) => setSelected((prev) =>
                        checked ? [...prev, opt.id] : prev.filter((id) => id !== opt.id),
                      )}
                    />
                  </Label>
                );
              })}
            </div>
          ) : null}
          {options.length === 0 || item.secret ? (
            <Input
              aria-label={item.question}
              type={item.secret ? "password" : "text"}
              autoComplete="off"
              placeholder={item.placeholder || (item.secret ? "输入后仅 Agent 可见…" : "可选补充…")}
              value={text}
              onChange={(e) => setText(e.target.value)}
              className="max-w-full"
            />
          ) : options.length > 0 && !item.secret ? (
            <Input
              aria-label="补充说明"
              autoComplete="off"
              placeholder={item.placeholder || "可选补充…"}
              value={text}
              onChange={(e) => setText(e.target.value)}
            />
          ) : null}
          <div className="flex flex-wrap gap-1.5">
            <Button
              type="button"
              size="compact"
              variant="primary"
              onClick={() =>
                onResolve?.({
                  requestId: item.requestId,
                  selected,
                  text: text.trim() || undefined,
                })
              }
            >
              提交回答
            </Button>
            <Button
              type="button"
              size="compact"
              variant="ghost"
              onClick={() => onResolve?.({ requestId: item.requestId, cancelled: true })}
            >
              跳过
            </Button>
          </div>
        </>
      )}
    </div>
  );
}
