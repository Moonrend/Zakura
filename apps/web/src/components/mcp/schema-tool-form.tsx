"use client";

import { useId, useMemo } from "react";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";

type JsonSchema = {
  type?: string | string[];
  title?: string;
  description?: string;
  default?: unknown;
  enum?: unknown[];
  properties?: Record<string, JsonSchema>;
  required?: string[];
  items?: JsonSchema;
  format?: string;
  minimum?: number;
  maximum?: number;
};

function primaryType(schema: JsonSchema): string {
  if (Array.isArray(schema.type)) {
    return schema.type.find((t) => t !== "null") ?? schema.type[0] ?? "string";
  }
  return schema.type ?? (schema.properties ? "object" : schema.enum ? "string" : "string");
}

function guessWidget(name: string, schema: JsonSchema): string {
  const t = primaryType(schema);
  const format = schema.format ?? "";
  const lower = name.toLowerCase();
  if (schema.enum?.length) return "enum";
  if (t === "boolean") return "boolean";
  if (t === "number" || t === "integer") return "number";
  if (t === "array" || t === "object") return "json";
  if (format === "uri" || format === "url" || lower.includes("url")) return "url";
  if (
    format === "password" ||
    lower.includes("secret") ||
    lower.includes("token") ||
    lower.includes("password") ||
    lower.includes("apikey") ||
    lower.includes("api_key")
  ) {
    return "password";
  }
  if (
    format === "textarea" ||
    lower === "command" ||
    lower.includes("content") ||
    lower.includes("body") ||
    lower.includes("prompt") ||
    lower.includes("query") ||
    lower.includes("script") ||
    (typeof schema.description === "string" && schema.description.length > 80)
  ) {
    return "textarea";
  }
  if (lower.includes("path") || lower.includes("file") || lower.includes("dir")) return "path";
  return "string";
}

export function SchemaToolForm({
  schema,
  value,
  onChange,
}: {
  schema: Record<string, unknown> | JsonSchema;
  value: Record<string, unknown>;
  onChange: (next: Record<string, unknown>) => void;
}) {
  const id = useId();
  const normalized = schema as JsonSchema;
  const properties = useMemo(
    () => normalized.properties ?? {},
    [normalized.properties],
  );
  const required = new Set(normalized.required ?? []);

  const entries = Object.entries(properties);
  if (!entries.length) {
    return (
      <Field>
        <FieldLabel htmlFor={`${id}-json`}>参数（JSON）</FieldLabel>
        <Textarea
          id={`${id}-json`}
          className="font-mono"
          rows={6}
          spellCheck={false}
          value={JSON.stringify(value, null, 2)}
          onChange={(e) => {
            try {
              const parsed = JSON.parse(e.target.value || "{}") as Record<string, unknown>;
              onChange(parsed);
            } catch {
              /* keep typing */
            }
          }}
        />
      </Field>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      {entries.map(([name, field]) => {
        const widget = guessWidget(name, field);
        const label = field.title || name;
        const current = value[name];
        const isRequired = required.has(name);
        const fieldId = `${id}-${name}`;

        if (widget === "boolean") {
          return (
            <Field key={name}>
              <Switch
                label={label}
                checked={Boolean(current)}
                onToggle={() => onChange({ ...value, [name]: !current })}
                className="px-0"
              />
              {field.description ? <FieldDescription>{field.description}</FieldDescription> : null}
            </Field>
          );
        }

        return (
          <Field key={name}>
            <FieldLabel htmlFor={fieldId}>
              {label}
              {isRequired ? "（必填）" : null}
            </FieldLabel>

            {widget === "enum" ? (
              <Select
                value={current != null ? String(current) : ""}
                onValueChange={(v) => {
                  if (v) onChange({ ...value, [name]: v });
                }}
              >
                <SelectTrigger id={fieldId} className="w-full" placeholder="选择…" />
                <SelectContent>
                  {(field.enum ?? []).map((opt, i) => (
                    <SelectItem key={String(opt)} index={i} value={String(opt)}>
                      {String(opt)}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            ) : null}

            {widget === "number" ? (
              <Input
                id={fieldId}
                type="number"
                value={current == null ? "" : String(current)}
                min={field.minimum}
                max={field.maximum}
                onChange={(e) => {
                  const next = { ...value };
                  if (e.target.value === "") {
                    delete next[name];
                  } else {
                    next[name] = Number(e.target.value);
                  }
                  onChange(next);
                }}
              />
            ) : null}

            {widget === "textarea" || widget === "json" ? (
              <Textarea
                id={fieldId}
                className={widget === "json" ? "font-mono" : undefined}
                rows={widget === "json" ? 5 : 3}
                spellCheck={widget === "json" ? false : undefined}
                value={
                  widget === "json"
                    ? typeof current === "string"
                      ? current
                      : JSON.stringify(current ?? (widget === "json" ? [] : ""), null, 2)
                    : current == null
                      ? ""
                      : String(current)
                }
                onChange={(e) => {
                  if (widget === "json") {
                    try {
                      onChange({ ...value, [name]: JSON.parse(e.target.value || "null") });
                    } catch {
                      onChange({ ...value, [name]: e.target.value });
                    }
                  } else {
                    onChange({ ...value, [name]: e.target.value });
                  }
                }}
              />
            ) : null}

            {widget === "string" ||
            widget === "url" ||
            widget === "password" ||
            widget === "path" ? (
              <Input
                id={fieldId}
                type={widget === "password" ? "password" : widget === "url" ? "url" : "text"}
                autoComplete={widget === "password" ? "off" : undefined}
                placeholder={
                  widget === "path"
                    ? "/data/…"
                    : widget === "url"
                      ? "https://…"
                      : undefined
                }
                value={current == null ? "" : String(current)}
                onChange={(e) => {
                  const next = { ...value };
                  if (e.target.value === "" && !isRequired && field.default === undefined) {
                    delete next[name];
                  } else {
                    next[name] = e.target.value;
                  }
                  onChange(next);
                }}
              />
            ) : null}

            {field.description ? <FieldDescription>{field.description}</FieldDescription> : null}
          </Field>
        );
      })}
    </div>
  );
}

/** Seed defaults from JSON Schema */
export function defaultsFromSchema(schema: Record<string, unknown>): Record<string, unknown> {
  const s = schema as JsonSchema;
  const out: Record<string, unknown> = {};
  for (const [name, field] of Object.entries(s.properties ?? {})) {
    if (field.default !== undefined) out[name] = field.default;
    else if (primaryType(field) === "boolean") out[name] = false;
    else if (primaryType(field) === "array") out[name] = [];
    else if (primaryType(field) === "object") out[name] = {};
  }
  return out;
}
