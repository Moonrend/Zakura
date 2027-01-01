// MCP elicitation (an MCP server asking the user for input during a tool
// call) and the "code: message" error text of the new tools. Pure helpers,
// kept apart from React so they can be tested.

import { api } from "@/lib/api";

export type ElicitationField = {
  id: string;
  type: "string" | "number" | "integer" | "boolean" | "array";
  minItems?: number;
  maxItems?: number;
  title: string;
  description?: string;
  required: boolean;
  /** enum values (string fields only), with display names when given. */
  options?: Array<{ value: string; label: string }>;
  format?: "email" | "uri" | "date" | "date-time";
  minLength?: number;
  maxLength?: number;
  minimum?: number;
  maximum?: number;
  default?: string | number | boolean | string[];
};

type Schema = Record<string, unknown>;
const object = (v: unknown): Schema | null => (v && typeof v === "object" && !Array.isArray(v) ? (v as Schema) : null);
const num = (v: unknown) => (typeof v === "number" && Number.isFinite(v) ? v : undefined);

/**
 * The flat form an MCP requestedSchema describes (type object, primitive
 * properties only, per the spec). Unsupported properties are skipped.
 */
export function elicitationFields(schema: unknown): ElicitationField[] {
  const root = object(schema);
  const props = object(root?.properties);
  if (!props) return [];
  const required = new Set(Array.isArray(root?.required) ? root!.required.filter((v): v is string => typeof v === "string") : []);
  const fields: ElicitationField[] = [];
  for (const [id, raw] of Object.entries(props)) {
    const prop = object(raw);
    if (!prop) continue;
    const type = prop.type;
    if (type === "array") {
      const items = object(prop.items);
      const options = Array.isArray(items?.enum) ? items.enum.flatMap(value => typeof value === "string" ? [{ value, label: value }] : [])
        : Array.isArray(items?.anyOf) ? items.anyOf.flatMap(raw => {
          const o = object(raw);
          return typeof o?.const === "string" ? [{ value: o.const, label: typeof o.title === "string" ? o.title : o.const }] : [];
        }) : [];
      if (options.length) fields.push({ id, type, options, required: required.has(id), title: typeof prop.title === "string" ? prop.title : id,
        description: typeof prop.description === "string" ? prop.description : undefined,
        minItems: num(prop.minItems), maxItems: num(prop.maxItems), default: Array.isArray(prop.default) ? prop.default.filter((v): v is string => typeof v === "string") : [] });
      continue;
    }
    if (type !== "string" && type !== "number" && type !== "integer" && type !== "boolean") continue;
    const title = typeof prop.title === "string" && prop.title.trim() ? prop.title.trim() : id;
    const field: ElicitationField = { id, type, title, required: required.has(id) };
    if (typeof prop.description === "string" && prop.description.trim()) field.description = prop.description.trim();
    if (type === "string") {
      const values = Array.isArray(prop.enum) ? prop.enum.filter((v): v is string => typeof v === "string") : [];
      const names = Array.isArray(prop.enumNames) ? prop.enumNames : [];
      const oneOf = Array.isArray(prop.oneOf) ? prop.oneOf.map(object).filter((o): o is Schema => Boolean(o && typeof o.const === "string")) : [];
      if (values.length) field.options = values.map((value, i) => ({ value, label: typeof names[i] === "string" ? names[i] as string : value }));
      else if (oneOf.length) field.options = oneOf.map((o) => ({ value: o.const as string, label: typeof o.title === "string" ? o.title : (o.const as string) }));
      if (prop.format === "email" || prop.format === "uri" || prop.format === "date" || prop.format === "date-time") field.format = prop.format;
      field.minLength = num(prop.minLength);
      field.maxLength = num(prop.maxLength);
    } else if (type !== "boolean") {
      field.minimum = num(prop.minimum);
      field.maximum = num(prop.maximum);
    }
    const def = prop.default;
    if ((type === "boolean" && typeof def === "boolean") || (type !== "boolean" && (typeof def === "string" || typeof def === "number"))) {
      field.default = def as string | number | boolean;
    }
    fields.push(field);
  }
  return fields;
}

/** Form values as typed: strings from inputs, booleans from switches. */
export type ElicitationValues = Record<string, string | boolean | string[] | undefined>;

export function initialElicitationValues(fields: ElicitationField[]): ElicitationValues {
  const values: ElicitationValues = {};
  for (const f of fields) {
    if (Array.isArray(f.default)) values[f.id] = f.default;
    else if (f.default === undefined) values[f.id] = f.type === "boolean" ? false : "";
    else values[f.id] = f.type === "boolean" ? Boolean(f.default) : String(f.default);
  }
  return values;
}

/**
 * Validates the form like the server will, so the user sees what to fix next
 * to the field. Returns the typed content and one Chinese sentence per field.
 */
export function validateElicitation(fields: ElicitationField[], values: ElicitationValues): {
  content: Record<string, string | number | boolean | string[]>;
  errors: Record<string, string>;
} {
  const content: Record<string, string | number | boolean | string[]> = {};
  const errors: Record<string, string> = {};
  for (const f of fields) {
    const raw = values[f.id];
    if (f.type === "array") {
      const selected = Array.isArray(raw) ? raw : [];
      if (!f.required && !selected.length) continue;
      if (selected.some(v => !f.options?.some(o => o.value === v))) errors[f.id] = "请从选项中选择";
      else if (selected.length < (f.minItems ?? 0)) errors[f.id] = `至少选择 ${f.minItems} 项`;
      else if (f.maxItems !== undefined && selected.length > f.maxItems) errors[f.id] = `最多选择 ${f.maxItems} 项`;
      else content[f.id] = selected;
      continue;
    }
    if (f.type === "boolean") {
      content[f.id] = raw === true;
      continue;
    }
    const text = typeof raw === "string" ? raw.trim() : "";
    if (!text) {
      if (f.required) errors[f.id] = "请填写这一项";
      continue;
    }
    if (f.type === "number" || f.type === "integer") {
      const n = Number(text);
      if (!Number.isFinite(n)) errors[f.id] = "请输入数字";
      else if (f.type === "integer" && !Number.isInteger(n)) errors[f.id] = "请输入整数";
      else if (f.minimum !== undefined && n < f.minimum) errors[f.id] = `不能小于 ${f.minimum}`;
      else if (f.maximum !== undefined && n > f.maximum) errors[f.id] = `不能大于 ${f.maximum}`;
      else content[f.id] = n;
      continue;
    }
    if (f.options && !f.options.some((o) => o.value === text)) errors[f.id] = "请从选项中选择";
    else if (f.minLength !== undefined && Array.from(text).length < f.minLength) errors[f.id] = `至少 ${f.minLength} 个字符`;
    else if (f.maxLength !== undefined && Array.from(text).length > f.maxLength) errors[f.id] = `最多 ${f.maxLength} 个字符`;
    else if (f.format === "email" && !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(text)) errors[f.id] = "请输入有效的邮箱地址";
    else if (f.format === "uri" && !/^[a-z][a-z0-9+.-]*:\S+$/i.test(text)) errors[f.id] = "请输入有效的网址";
    else if (f.format === "date" && (!/^\d{4}-\d{2}-\d{2}$/.test(text) || !Number.isFinite(Date.parse(text)) || new Date(text).toISOString().slice(0, 10) !== text)) errors[f.id] = "请输入日期（YYYY-MM-DD）";
    else if (f.format === "date-time" && (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/i.test(text) || !Number.isFinite(Date.parse(text)))) errors[f.id] = "请输入带时区的日期和时间";
    else content[f.id] = text;
  }
  return { content, errors };
}

/**
 * How a URL-mode elicitation shows its address: the full URL split around the
 * host so the host can be emphasized, and whether the host uses punycode
 * (xn--), which can disguise a look-alike domain.
 */
export function elicitationUrlView(url: string, serverHost?: string): {
  valid: boolean;
  before: string;
  host: string;
  after: string;
  punycode: boolean;
  https: boolean;
} {
  let parsed: URL;
  try {
    parsed = new URL(url);
  } catch {
    return { valid: false, before: "", host: "", after: url, punycode: false, https: false };
  }
  // Keep the original representation, including IDNs, ports and query escapes.
  const parts = /^(https?:\/\/)(\[[^\]]+\]|[^\s:/?#@\\]+)(.*)$/i.exec(url);
  const valid = !!parts && !parsed.username && !parsed.password && !/[\s\\]/.test(url);
  const host = valid ? parts![2]! : "";
  const punycode = [parsed.hostname, serverHost ?? ""].some(h => /(^|\.)xn--/i.test(h)) || /[^\x00-\x7f]/.test(host);
  return { valid, before: valid ? parts![1]! : "", host, after: valid ? parts![3]! : url, punycode, https: parsed.protocol === "https:" };
}

/**
 * "code: message" error text from the new tools: the message for the user,
 * the code for a tooltip. Text without that shape is returned as the message.
 */
export function splitCodedError(text: string): { code: string; message: string } {
  const match = /^([a-z][a-z0-9_.-]{1,63}):\s+([\s\S]+)$/.exec(text.trim());
  if (!match) return { code: "", message: text.trim() };
  return { code: match[1]!, message: match[2]!.trim() };
}

export type ElicitationAction = "accept" | "decline" | "cancel";

/** Answers an MCP elicitation (ACP elicitations keep their own endpoint). */
export function resolveMcpElicitation(
  agentId: string,
  sessionId: string,
  body: { requestId: string; action: ElicitationAction; content?: Record<string, unknown> },
) {
  return api(`/api/agents/${encodeURIComponent(agentId)}/sessions/${encodeURIComponent(sessionId)}/mcp/elicitations`, {
    method: "POST",
    json: body,
  });
}

/** Chinese for a failed answer: 409 expired/answered, 400 the server's schema message. */
export function elicitationAnswerError(error: unknown): string {
  const status = (error as { status?: unknown } | null)?.status;
  if (status === 409) return "这个请求已过期或已有回答";
  const message = error instanceof Error ? error.message : "";
  if (status === 400 && message) return splitCodedError(message).message;
  return "提交失败，请重试";
}
