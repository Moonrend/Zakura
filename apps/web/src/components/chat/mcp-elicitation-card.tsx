"use client";

import { useMemo, useState } from "react";
import { ExternalLink, TriangleAlert } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import type { TimelineItem } from "@/lib/cloud-agent";
import {
  elicitationAnswerError,
  elicitationFields,
  elicitationUrlView,
  initialElicitationValues,
  resolveMcpElicitation,
  validateElicitation,
  type ElicitationAction,
  type ElicitationValues,
} from "@/lib/mcp-elicitation";
import { cn } from "@/lib/utils";
import { resolveAcpElicitation } from "@/lib/acp";

type Item = Extract<TimelineItem, { kind: "elicitation" }>;

const RESOLVED_LABELS: Record<string, string> = { accept: "已提交", decline: "已拒绝", cancel: "已取消" };

/**
 * An MCP server asking the user during a tool call. Form mode renders the
 * flat schema for review and editing before submit; URL mode shows the full
 * address with its host emphasized and opens it only on 「打开并继续」.
 */
export function McpElicitationCard({ item, agentId, sessionId }: { item: Item; agentId?: string | null; sessionId?: string | null }) {
  const fields = useMemo(() => (item.mode === "form" ? elicitationFields(item.requestedSchema) : []), [item.mode, item.requestedSchema]);
  const [values, setValues] = useState<ElicitationValues>(() => initialElicitationValues(fields));
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [busy, setBusy] = useState<ElicitationAction | null>(null);
  const [error, setError] = useState("");
  const [answered, setAnswered] = useState<ElicitationAction | null>(null);
  // Checked once at render: no countdown timer.
  const expired = Boolean(item.expiresAt && Date.parse(item.expiresAt) <= Date.now());

  const resolvedLabel = item.resolved
    ? item.resolved.completed
      ? "已完成"
      : RESOLVED_LABELS[item.resolved.action ?? (item.resolved.cancelled ? "cancel" : "accept")]
    : answered
      ? RESOLVED_LABELS[answered]
      : expired
        ? "已过期"
        : null;

  async function answer(action: ElicitationAction, content?: Record<string, unknown>) {
    if (!agentId || !sessionId || busy) return;
    setBusy(action);
    setError("");
    try {
      const submit = item.source === "acp" ? resolveAcpElicitation : resolveMcpElicitation;
      await submit(agentId, sessionId, { requestId: item.requestId, action, ...(content ? { content } : {}) });
      setAnswered(action);
    } catch (err) {
      setError(elicitationAnswerError(err));
    } finally {
      setBusy(null);
    }
  }

  const header = (
    <div className="flex min-w-0 flex-col gap-0.5">
      {item.server ? <span className="truncate text-caption text-muted-foreground" title={item.server}>{item.server}</span> : null}
      <span className="font-medium wrap-anywhere">{item.message || (item.mode === "url" ? "需要打开链接" : "需要补充信息")}</span>
    </div>
  );

  if (resolvedLabel) {
    return (
      <div className="my-2 w-full space-y-1 rounded-lg border border-border/50 px-3 py-2.5 text-sm">
        {header}
        <div className="text-xs text-muted-foreground">{resolvedLabel}</div>
      </div>
    );
  }

  if (item.mode === "url") {
    const view = elicitationUrlView(item.url ?? "", item.urlHost);
    return (
      <div className="my-2 w-full space-y-2 rounded-lg border border-border/50 px-3 py-2.5 text-sm">
        {header}
        {/* Plain text, never a link: the address opens only through the button below. */}
        <p dir="ltr" className="font-mono text-xs break-all text-muted-foreground">
          {view.before}
          <span className="font-medium text-foreground">{view.host}</span>
          {view.after}
        </p>
        {view.punycode ? (
          <p className="flex items-start gap-1.5 text-xs text-foreground">
            <TriangleAlert aria-hidden className="mt-0.5 size-3.5 shrink-0" />
            这个网址的域名含有特殊字符（xn--），可能伪装成别的网站，请确认是你预期的地址。
          </p>
        ) : !view.https && view.valid ? (
          <p className="text-xs text-foreground">这个网址没有使用 HTTPS。</p>
        ) : null}
        {error ? <p role="alert" className="text-xs text-destructive">{error}</p> : null}
        <div className="flex flex-wrap gap-1.5">
          <Button
            size="compact"
            variant="primary"
            leadingIcon={ExternalLink}
            disabled={!view.valid || !agentId || !sessionId || Boolean(busy)}
            loading={busy === "accept"}
            onClick={() => {
              // Opened only on this click, without giving the page a handle back.
              window.open(item.url, "_blank", "noopener,noreferrer");
              void answer("accept");
            }}
          >
            打开并继续
          </Button>
          <Button size="compact" variant="ghost" disabled={Boolean(busy)} loading={busy === "decline"} onClick={() => void answer("decline")}>
            拒绝
          </Button>
          <Button size="compact" variant="ghost" disabled={Boolean(busy)} loading={busy === "cancel"} onClick={() => void answer("cancel")}>
            取消
          </Button>
        </div>
      </div>
    );
  }

  return (
    <form
      className="my-2 w-full space-y-2.5 rounded-lg border border-border/50 px-3 py-2.5 text-sm"
      onSubmit={(e) => {
        e.preventDefault();
        const checked = validateElicitation(fields, values);
        setErrors(checked.errors);
        if (Object.keys(checked.errors).length === 0) void answer("accept", checked.content);
      }}
    >
      {header}
      {fields.map((f) => (
        <div key={f.id} className="flex flex-col gap-1">
          {f.type === "boolean" ? (
            <Switch
              size="compact"
              label={f.title}
              checked={values[f.id] === true}
              onToggle={() => setValues((prev) => ({ ...prev, [f.id]: prev[f.id] !== true }))}
              className="w-fit p-0"
            />
          ) : (
            <>
              <label htmlFor={`${item.requestId}-${f.id}`} className="text-xs text-muted-foreground">
                {f.title}
                {f.required ? " *" : ""}
              </label>
              {f.type === "array" ? (
                <div className="flex flex-wrap gap-3">{f.options?.map(o => {
                  const value = values[f.id];
                  const current = Array.isArray(value) ? value : [];
                  return <label key={o.value} className="inline-flex items-center gap-1.5"><input type="checkbox" checked={current.includes(o.value)} onChange={e => {
                    const next = e.target.checked ? [...current, o.value] : current.filter(v => v !== o.value);
                    setValues(prev => ({ ...prev, [f.id]: next }));
                  }} />{o.label}</label>;
                })}</div>
              ) : f.options ? (
                <Select
                  size="compact"
                  value={typeof values[f.id] === "string" ? (values[f.id] as string) : ""}
                  onValueChange={(v) => setValues((prev) => ({ ...prev, [f.id]: v }))}
                >
                  <SelectTrigger id={`${item.requestId}-${f.id}`} className="w-56" placeholder="请选择" />
                  <SelectContent>
                    {f.options.map((o, i) => (
                      <SelectItem key={o.value} index={i} value={o.value}>{o.label}</SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              ) : (
                <Input
                  id={`${item.requestId}-${f.id}`}
                  size="compact"
                  type={f.type === "string" ? (f.format === "email" ? "email" : "text") : "number"}
                  step={f.type === "number" ? "any" : undefined}
                  className="max-w-72"
                  aria-invalid={errors[f.id] ? true : undefined}
                  value={typeof values[f.id] === "string" ? (values[f.id] as string) : ""}
                  onChange={(e) => {
                    const v = e.target.value;
                    setValues((prev) => ({ ...prev, [f.id]: v }));
                  }}
                />
              )}
            </>
          )}
          {f.description ? <span className="text-xs text-muted-foreground">{f.description}</span> : null}
          {errors[f.id] ? <span role="alert" className="text-xs text-destructive">{errors[f.id]}</span> : null}
        </div>
      ))}
      {error ? <p role="alert" className="text-xs text-destructive">{error}</p> : null}
      <div className={cn("flex flex-wrap gap-1.5", fields.length === 0 && "pt-0.5")}>
        <Button type="submit" size="compact" variant="primary" loading={busy === "accept"} disabled={Boolean(busy)}>
          提交
        </Button>
        <Button type="button" size="compact" variant="ghost" disabled={Boolean(busy)} loading={busy === "decline"} onClick={() => void answer("decline")}>
          拒绝
        </Button>
        <Button type="button" size="compact" variant="ghost" disabled={Boolean(busy)} loading={busy === "cancel"} onClick={() => void answer("cancel")}>
          取消
        </Button>
      </div>
    </form>
  );
}
