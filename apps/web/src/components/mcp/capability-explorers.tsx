"use client";

import { useMemo, useState } from "react";
import { Play } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Field, FieldLabel } from "@/components/ui/field";
import { CodeBlock } from "@/components/ui/code-block";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { EmptyState, ListGroup, ListRow } from "@/components/settings-shell";
import {
  SchemaToolForm,
  defaultsFromSchema,
} from "@/components/mcp/schema-tool-form";

export type ToolExposure = "direct" | "deferred" | "hidden";
const exposureItems = [
  { value: "direct", label: "始终列出" },
  { value: "deferred", label: "按需发现" },
  { value: "hidden", label: "隐藏" },
];

export function ToolExposureSelect({ value, disabled, onChange, label }: {
  value: ToolExposure; disabled?: boolean; onChange: (value: ToolExposure) => void; label: string;
}) {
  return (
    <Select size="compact" value={value} disabled={disabled} onValueChange={(next) => { if (next) onChange(next as ToolExposure); }}>
      <SelectTrigger aria-label={label} />
      <SelectContent>
        {exposureItems.map((item, i) => (
          <SelectItem key={item.value} index={i} value={item.value}>{item.label}</SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

export type McpToolAnnotations = {
  title?: string;
  readOnlyHint?: boolean;
  destructiveHint?: boolean;
  idempotentHint?: boolean;
  openWorldHint?: boolean;
};

export type McpIcon = { src: string; mimeType?: string; sizes?: string[]; theme?: "light" | "dark" };

export type McpToolRow = {
  qualifiedName: string;
  title?: string;
  annotations?: McpToolAnnotations;
  icons?: McpIcon[];
  description?: string;
  providerId?: string;
  instanceId?: string;
  inputSchema?: Record<string, unknown>;
  outputSchema?: Record<string, unknown>;
  localName?: string;
  spaceScoped?: boolean;
};

export type McpResourceRow = {
  uri: string;
  name: string;
  description?: string;
  mimeType?: string;
  title?: string;
  providerId?: string;
  instanceId?: string;
};

export type McpPromptRow = {
  name: string;
  description?: string;
  title?: string;
  arguments?: Array<{ name: string; description?: string; required?: boolean }>;
  providerId?: string;
  instanceId?: string;
};

export type McpResourceTemplateRow = {
  uriTemplate: string;
  name: string;
  description?: string;
  mimeType?: string;
  title?: string;
  providerId?: string;
  instanceId?: string;
};

function SectionTitle({ children }: { children: React.ReactNode }) {
  return <h2 className="text-subtitle font-medium">{children}</h2>;
}

function JsonResult({ text, maxHeight = 256 }: { text: string; maxHeight?: number }) {
  return <CodeBlock code={text} language="json" wrap maxHeight={maxHeight} />;
}

// MCP lets tools carry a display title at the top level (2025-06-18+) or in
// annotations (2025-03-26).
export function mcpToolTitle(tool: Pick<McpToolRow, "title" | "annotations">): string | undefined {
  const title = tool.title?.trim() || tool.annotations?.title?.trim();
  return title || undefined;
}

// Only https and inline image icons are shown (SEP-973 forbids other schemes).
export function mcpToolIcon(tool: McpToolRow): string | undefined {
  return tool.icons?.find((icon) => typeof icon?.src === "string" && /^(https:\/\/|data:image\/)/i.test(icon.src.trim()))?.src;
}

// Behavior hints are declared by the server and not verified by Zakura.
export function mcpToolHints(annotations?: McpToolAnnotations): string[] {
  if (!annotations) return [];
  const hints: string[] = [];
  if (annotations.readOnlyHint === true) hints.push("只读");
  if (annotations.readOnlyHint !== true && annotations.destructiveHint === true) hints.push("可能修改或删除数据");
  if (annotations.readOnlyHint !== true && annotations.destructiveHint === false) hints.push("只做增量修改");
  if (annotations.idempotentHint === true) hints.push("可重复调用");
  if (annotations.openWorldHint === true) hints.push("会访问外部系统");
  if (annotations.openWorldHint === false) hints.push("不访问外部系统");
  return hints;
}

/** The server's tool icon at 16px, rendered only when it passes the scheme guard. */
export function McpToolIcon({ tool }: { tool: McpToolRow }) {
  const src = mcpToolIcon(tool);
  if (!src) return null;
  return <img src={src} alt="" width={16} height={16} loading="lazy" referrerPolicy="no-referrer" className="size-4 shrink-0 rounded-[4px] object-contain" />;
}

/** Plain-text line for the server-declared behavior hints, or null. */
export function mcpToolHintsText(annotations?: McpToolAnnotations): string | null {
  const hints = mcpToolHints(annotations);
  return hints.length ? `服务器声明：${hints.join("、")}（未经验证）` : null;
}

type ToolCallView = { isError: boolean; structured?: string; full: string };

function toolCallView(result: unknown): ToolCallView {
  const full = JSON.stringify(result, null, 2);
  if (!result || typeof result !== "object") return { isError: false, full };
  const value = result as { isError?: unknown; structuredContent?: unknown };
  return {
    isError: value.isError === true,
    structured: value.structuredContent === undefined ? undefined : JSON.stringify(value.structuredContent, null, 2),
    full,
  };
}

export function McpToolsExplorer({
  spaceId,
  tools,
  emptyHint = "暂无工具",
  exposure,
}: {
  spaceId?: string;
  tools: McpToolRow[];
  emptyHint?: string;
  exposure?: {
    value: (tool: McpToolRow) => ToolExposure;
    onChange: (tool: McpToolRow, value: ToolExposure) => void;
    disabled?: boolean;
  };
}) {
  const [selected, setSelected] = useState<McpToolRow | null>(null);
  const [args, setArgs] = useState<Record<string, unknown>>({});
  const [result, setResult] = useState<ToolCallView | null>(null);
  const [calling, setCalling] = useState(false);

  function selectTool(t: McpToolRow) {
    setSelected(t);
    setArgs(defaultsFromSchema(t.inputSchema ?? { type: "object", properties: {} }));
    setResult(null);
  }

  async function runTool() {
    if (!selected) return;
    setCalling(true);
    setResult(null);
    try {
      const res = await api<{ ok: boolean; result: unknown }>("/api/mcp/call", {
        method: "POST",
        json: {
          spaceId,
          instanceId: selected.instanceId,
          toolName: selected.localName ?? selected.qualifiedName,
          qualifiedName: selected.qualifiedName,
          arguments: args,
        },
      });
      const view = toolCallView(res.result);
      setResult(view);
      if (!res.ok || view.isError) toast.error("工具返回错误");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setCalling(false);
    }
  }

  const selectedIndex = selected ? tools.findIndex((t) => t.qualifiedName === selected.qualifiedName) : -1;

  return (
    <div className="grid gap-8 lg:grid-cols-2">
      <section className="flex min-w-0 flex-col gap-3">
        <SectionTitle>工具（{tools.length}）</SectionTitle>
        <div className="max-h-[520px] overflow-auto rounded-xl border border-border bg-card">
          <Table selectedIndices={selectedIndex >= 0 ? [selectedIndex] : undefined}>
            <TableHeader>
              <TableRow>
                <TableHead>工具</TableHead>
                {exposure ? <TableHead className="w-36">展示方式</TableHead> : null}
              </TableRow>
            </TableHeader>
            <TableBody>
              {tools.map((t, i) => (
                <TableRow key={t.qualifiedName} index={i}>
                  <TableCell className="p-0">
                    <button
                      type="button"
                      aria-pressed={selected?.qualifiedName === t.qualifiedName}
                      className="block w-full min-w-0 cursor-pointer px-3 py-(--table-cell-py) text-left outline-none focus-visible:ring-1 focus-visible:ring-[color:var(--focus-ring,#6B97FF)]"
                      onClick={() => selectTool(t)}
                    >
                      {mcpToolTitle(t) ? (
                        <>
                          <span className="block truncate text-body text-foreground">{mcpToolTitle(t)}</span>
                          <code className="block truncate font-mono text-caption">{t.localName ?? t.qualifiedName}</code>
                        </>
                      ) : (
                        <code className="block truncate font-mono text-body text-foreground">{t.localName ?? t.qualifiedName}</code>
                      )}
                      {t.description ? (
                        <span className="block max-w-[320px] truncate text-caption">{t.description}</span>
                      ) : null}
                    </button>
                  </TableCell>
                  {exposure ? (
                    <TableCell>
                      <ToolExposureSelect value={exposure.value(t)} disabled={exposure.disabled} label={`${t.localName ?? t.qualifiedName} 展示方式`} onChange={(value) => exposure.onChange(t, value)} />
                    </TableCell>
                  ) : null}
                </TableRow>
              ))}
              {!tools.length ? <TableEmpty columns={exposure ? 2 : 1} title={emptyHint} /> : null}
            </TableBody>
          </Table>
        </div>
      </section>

      <section className="flex min-w-0 flex-col gap-3">
        <SectionTitle>试用</SectionTitle>
        {selected ? (
          <div className="flex min-w-0 flex-col gap-4">
            <div className="flex min-w-0 items-start gap-2">
              <span className="mt-0.5 flex shrink-0 empty:hidden"><McpToolIcon tool={selected} /></span>
              <div className="min-w-0">
                {mcpToolTitle(selected) ? <p className="text-body font-medium">{mcpToolTitle(selected)}</p> : null}
                <code className="block font-mono text-body wrap-anywhere">{selected.qualifiedName}</code>
                {selected.description ? (
                  <p className="text-caption text-muted-foreground">{selected.description}</p>
                ) : null}
                {mcpToolHintsText(selected.annotations) ? (
                  <p className="text-caption text-muted-foreground">{mcpToolHintsText(selected.annotations)}</p>
                ) : null}
              </div>
            </div>
            <SchemaToolForm
              schema={selected.inputSchema ?? { type: "object", properties: {} }}
              value={args}
              onChange={setArgs}
            />
            {selected.outputSchema ? (
              <details className="flex flex-col gap-2">
                <summary className="cursor-pointer text-caption text-muted-foreground hover:text-foreground">
                  输出格式
                </summary>
                <div className="pt-2">
                  <JsonResult text={JSON.stringify(selected.outputSchema, null, 2)} maxHeight={192} />
                </div>
              </details>
            ) : null}
            <div>
              <Button leadingIcon={Play} loading={calling} onClick={() => void runTool()}>
                运行
              </Button>
            </div>
            {result ? (
              <div className="flex min-w-0 flex-col gap-2">
                {result.isError ? <p className="text-caption text-destructive" role="alert">工具返回了错误结果</p> : null}
                {result.structured !== undefined ? (
                  <>
                    <p className="text-caption text-muted-foreground">结构化输出</p>
                    <JsonResult text={result.structured} />
                    <details className="flex flex-col gap-2">
                      <summary className="cursor-pointer text-caption text-muted-foreground hover:text-foreground">完整结果</summary>
                      <div className="pt-2">
                        <JsonResult text={result.full} />
                      </div>
                    </details>
                  </>
                ) : (
                  <JsonResult text={result.full} />
                )}
              </div>
            ) : null}
          </div>
        ) : (
          <p className="text-body text-muted-foreground">选择一个工具，填写参数后运行。</p>
        )}
      </section>
    </div>
  );
}

export function McpResourcesExplorer({
  spaceId,
  resources,
  templates = [],
  emptyHint = "暂无资源",
}: {
  spaceId?: string;
  resources: McpResourceRow[];
  templates?: McpResourceTemplateRow[];
  emptyHint?: string;
}) {
  const [selected, setSelected] = useState<McpResourceRow | null>(null);
  const [resultText, setResultText] = useState("");
  const [reading, setReading] = useState(false);

  async function readResource(row: McpResourceRow) {
    setSelected(row);
    setReading(true);
    setResultText("");
    try {
      const res = await api<{ ok: boolean; result: unknown }>("/api/mcp/resources/read", {
        method: "POST",
        json: { spaceId, instanceId: row.instanceId, uri: row.uri },
      });
      setResultText(JSON.stringify(res.result, null, 2));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setReading(false);
    }
  }

  return (
    <div className="flex flex-col gap-8">
      <div className="grid gap-8 lg:grid-cols-2">
        <section className="flex min-w-0 flex-col gap-3">
          <SectionTitle>资源（{resources.length}）</SectionTitle>
          <ListGroup aria-label="资源" className="max-h-[420px] overflow-auto">
            {resources.map((r) => (
              <ListRow
                key={r.uri}
                title={r.title || r.name}
                description={r.description || r.uri}
                className={selected?.uri === r.uri ? "bg-selected" : undefined}
                onClick={() => void readResource(r)}
              />
            ))}
            {!resources.length ? <EmptyState title={emptyHint} /> : null}
          </ListGroup>
        </section>

        <section className="flex min-w-0 flex-col gap-3">
          <SectionTitle>内容</SectionTitle>
          {selected ? (
            <div className="flex min-w-0 flex-col gap-4">
              <div className="min-w-0">
                <p className="text-body font-medium">{selected.title || selected.name}</p>
                <code className="block font-mono text-caption break-all text-muted-foreground">{selected.uri}</code>
              </div>
              <div>
                <Button variant="secondary" size="compact" loading={reading} onClick={() => void readResource(selected)}>
                  重新读取
                </Button>
              </div>
              {resultText ? <JsonResult text={resultText} maxHeight={320} /> : null}
            </div>
          ) : (
            <p className="text-body text-muted-foreground">选择一个资源查看内容。</p>
          )}
        </section>
      </div>

      {templates.length > 0 ? (
        <section className="flex min-w-0 flex-col gap-3">
          <SectionTitle>资源模板（{templates.length}）</SectionTitle>
          <div className="overflow-auto rounded-xl border border-border bg-card">
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>名称</TableHead>
                  <TableHead>URI 模板</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {templates.map((t, i) => (
                  <TableRow key={t.uriTemplate} index={i}>
                    <TableCell>
                      <span className="block text-foreground">{t.title || t.name}</span>
                      {t.description ? (
                        <span className="block max-w-[280px] truncate text-caption">{t.description}</span>
                      ) : null}
                    </TableCell>
                    <TableCell>
                      <code className="font-mono text-caption break-all">{t.uriTemplate}</code>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        </section>
      ) : null}
    </div>
  );
}

export function McpPromptsExplorer({
  spaceId,
  prompts,
  emptyHint = "暂无 Prompts",
}: {
  spaceId?: string;
  prompts: McpPromptRow[];
  emptyHint?: string;
}) {
  const [selected, setSelected] = useState<McpPromptRow | null>(null);
  const [args, setArgs] = useState<Record<string, string>>({});
  const [resultText, setResultText] = useState("");
  const [calling, setCalling] = useState(false);

  const argSchema = useMemo(() => {
    const properties: Record<string, { type: string; description?: string }> = {};
    const required: string[] = [];
    for (const a of selected?.arguments ?? []) {
      properties[a.name] = {
        type: "string",
        description: a.description,
      };
      if (a.required) required.push(a.name);
    }
    return { type: "object", properties, required };
  }, [selected]);

  function selectPrompt(p: McpPromptRow) {
    setSelected(p);
    const next: Record<string, string> = {};
    for (const a of p.arguments ?? []) next[a.name] = "";
    setArgs(next);
    setResultText("");
  }

  async function runPrompt() {
    if (!selected) return;
    setCalling(true);
    setResultText("");
    try {
      const res = await api<{ ok: boolean; result: unknown }>("/api/mcp/prompts/get", {
        method: "POST",
        json: {
          spaceId,
          instanceId: selected.instanceId,
          name: selected.name,
          arguments: args,
        },
      });
      setResultText(JSON.stringify(res.result, null, 2));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setCalling(false);
    }
  }

  return (
    <div className="grid gap-8 lg:grid-cols-2">
      <section className="flex min-w-0 flex-col gap-3">
        <SectionTitle>Prompts（{prompts.length}）</SectionTitle>
        <ListGroup aria-label="Prompts" className="max-h-[520px] overflow-auto">
          {prompts.map((p) => (
            <ListRow
              key={p.name}
              title={p.name}
              description={p.description || p.title}
              className={selected?.name === p.name ? "bg-selected" : undefined}
              onClick={() => selectPrompt(p)}
            />
          ))}
          {!prompts.length ? <EmptyState title={emptyHint} /> : null}
        </ListGroup>
      </section>

      <section className="flex min-w-0 flex-col gap-3">
        <SectionTitle>获取</SectionTitle>
        {selected ? (
          <div className="flex min-w-0 flex-col gap-4">
            <div className="min-w-0">
              <code className="block font-mono text-body wrap-anywhere">{selected.name}</code>
              {selected.description || selected.title ? (
                <p className="text-caption text-muted-foreground">{selected.description || selected.title}</p>
              ) : null}
            </div>
            {(selected.arguments?.length ?? 0) > 0 ? (
              <SchemaToolForm
                schema={argSchema}
                value={args}
                onChange={(next) => {
                  const out: Record<string, string> = {};
                  for (const [k, v] of Object.entries(next)) {
                    out[k] = v == null ? "" : String(v);
                  }
                  setArgs(out);
                }}
              />
            ) : (
              <p className="text-caption text-muted-foreground">没有参数。</p>
            )}
            <div>
              <Button leadingIcon={Play} loading={calling} onClick={() => void runPrompt()}>
                获取
              </Button>
            </div>
            {resultText ? <JsonResult text={resultText} /> : null}
          </div>
        ) : (
          <p className="text-body text-muted-foreground">选择一个 Prompt，填写参数后获取。</p>
        )}
      </section>
    </div>
  );
}

/** Prompt 参数补全（completion/complete）简易面板 */
export function McpPromptCompletePanel({
  spaceId,
  instanceId,
  promptName,
  argumentName,
}: {
  spaceId?: string;
  instanceId?: string;
  promptName: string;
  argumentName: string;
}) {
  const [value, setValue] = useState("");
  const [suggestions, setSuggestions] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);
  const inputId = `mcp-complete-${promptName}-${argumentName}`;

  async function runComplete() {
    setBusy(true);
    try {
      const res = await api<{
        ok: boolean;
        result: { completion?: { values?: string[] } };
      }>("/api/mcp/complete", {
        method: "POST",
        json: {
          spaceId,
          instanceId,
          params: {
            ref: { type: "ref/prompt", name: promptName },
            argument: { name: argumentName, value },
          },
        },
      });
      setSuggestions(res.result.completion?.values ?? []);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Field>
      <FieldLabel htmlFor={inputId}>补全 {argumentName}</FieldLabel>
      <div className="flex gap-2">
        <Input
          id={inputId}
          size="compact"
          value={value}
          onChange={(e) => setValue(e.target.value)}
          placeholder="输入前缀…"
        />
        <Button size="compact" variant="secondary" loading={busy} onClick={() => void runComplete()}>
          补全
        </Button>
      </div>
      {suggestions.length > 0 ? (
        <ul className="flex flex-col gap-1 text-caption text-muted-foreground">
          {suggestions.map((s) => (
            <li key={s}>
              <button
                type="button"
                className="cursor-pointer hover:text-foreground"
                onClick={() => setValue(s)}
              >
                {s}
              </button>
            </li>
          ))}
        </ul>
      ) : null}
    </Field>
  );
}
