"use client";

import { X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Tooltip } from "@/components/ui/tooltip";
import type { UseSessionResources } from "@/hooks/use-session-resources";

// One quiet line above the composer when the conversation's computer or model
// is gone: what happened, the one switch that fixes it, a way to choose
// something else, and dismiss. Presentational: state comes from
// useSessionResources.
export function SessionResourceNotice({ resources }: { resources: UseSessionResources }) {
  const { notice, busy, error, run, dismiss } = resources;
  if (!notice) return null;
  return (
    <div className="flex flex-col gap-1.5 pb-2">
      <div
        role="status"
        className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 rounded-xl border border-border bg-card py-1.5 pl-3 pr-1.5"
      >
        <span className="min-w-0 flex-1 text-body text-foreground wrap-anywhere">{notice.message}</span>
        <span className="flex shrink-0 items-center gap-1">
          {notice.secondary ? (
            <Button size="compact" variant="ghost" disabled={busy} onClick={() => void run(notice.secondary!.action)}>
              {notice.secondary.label}
            </Button>
          ) : null}
          <Button size="compact" variant="primary" loading={busy} onClick={() => void run(notice.primary.action)}>
            {notice.primary.label}
          </Button>
          <Tooltip content="不再提示">
            <Button size="icon-compact" variant="ghost" aria-label="不再提示" disabled={busy} onClick={dismiss}>
              <X />
            </Button>
          </Tooltip>
        </span>
      </div>
      {error ? <p role="alert" className="px-3 text-caption text-destructive">{error}</p> : null}
    </div>
  );
}
