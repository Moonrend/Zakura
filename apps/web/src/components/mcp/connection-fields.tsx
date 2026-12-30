"use client";

import { safeConnectionText } from "@/lib/connection-text";
import { useId, type ReactNode } from "react";
import { Input } from "@/components/ui/input";
import { InputCopy } from "@/components/ui/input-copy";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import type { McpAuthMode } from "@/lib/mcp-config";
import type { McpProviderAuthHint } from "@/lib/plugins";

export type HeaderPreset = "bearer" | "x-api-key" | "custom";

export function McpConnectionError({ error, secrets = [] }: {
  error: string;
  secrets?: string[];
}) {
  const message = /missing_api_key|no valid api key/i.test(error)
    ? "缺少有效的 API Key，请填写密钥后重试。"
    : /\b401\b|unauthorized|invalid_token|AUTH_REQUIRED|missing required Authorization/i.test(error)
      ? "认证失败（401），请更换密钥或重新授权。"
      : /\b403\b|forbidden|insufficient_scope/i.test(error)
        ? "权限不足（403），请检查账号或密钥的访问权限。"
        : /clientId required|自备 OAuth Client ID/i.test(error)
          ? "请使用自己的 OAuth 应用并填写 Client ID。"
          : /mcpUrl required|no HTTP URL/i.test(error)
            ? "请填写完整的服务地址。"
            : /未公开标准 OAuth 授权入口/.test(error)
              ? "服务不支持 OAuth，请尝试 API Key。"
              : safeConnectionText(error, secrets);
  return <p role="alert" className="text-body whitespace-pre-wrap wrap-anywhere text-destructive">{message}</p>;
}

const MODE_LABELS: Record<McpAuthMode, string> = { apiKey: "API Key", oauth: "OAuth", none: "无需认证" };
const HEADER_LABELS: Record<HeaderPreset, string> = { bearer: "Bearer", "x-api-key": "X-API-Key", custom: "自定义" };

/** Rare options folded under 高级; the Accordion bleeds 12px so its label lines up with the fields. */
function Advanced({ open, onOpenChange, defaultOpen, children }: {
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  defaultOpen?: boolean;
  children: ReactNode;
}) {
  const controlled = open !== undefined;
  return (
    <Accordion
      type="single"
      collapsible
      {...(controlled
        ? { value: open ? "advanced" : "", onValueChange: (v: string) => onOpenChange?.(v === "advanced") }
        : { defaultValue: defaultOpen ? "advanced" : undefined })}
      className="-mx-3 w-auto max-w-none"
    >
      <AccordionItem value="advanced" highlight="trigger">
        <AccordionTrigger>高级</AccordionTrigger>
        <AccordionContent>
          <div className="flex flex-col gap-4 pt-2 text-foreground">{children}</div>
        </AccordionContent>
      </AccordionItem>
    </Accordion>
  );
}

export function McpAuthFields({
  modes, mode, onModeChange, disabled, hint, apiKey, onKeyChange, hasKey,
  header, onHeaderChange, customHeader, onCustomHeaderChange,
  ownClient, onOwnClientChange, redirectUri, clientId, onClientIdChange,
  clientSecret, onClientSecretChange, hasClientSecret,
}: {
  modes: readonly McpAuthMode[];
  mode: McpAuthMode;
  onModeChange: (mode: McpAuthMode) => void;
  disabled?: boolean;
  hint: McpProviderAuthHint;
  apiKey: string;
  onKeyChange: (key: string) => void;
  hasKey?: boolean;
  header: HeaderPreset;
  onHeaderChange: (preset: HeaderPreset) => void;
  customHeader: string;
  onCustomHeaderChange: (name: string) => void;
  ownClient: boolean;
  onOwnClientChange: (next: boolean) => void;
  redirectUri: string | null;
  clientId: string;
  onClientIdChange: (value: string) => void;
  clientSecret: string;
  onClientSecretChange: (value: string) => void;
  hasClientSecret?: boolean;
}) {
  const id = useId();
  return (
    <fieldset disabled={disabled} className="m-0 flex min-w-0 flex-col gap-4 border-0 p-0">
      <legend className="sr-only">认证方式</legend>
      {modes.length > 1 ? (
        <Field>
          <FieldLabel htmlFor={`${id}-mode`}>认证方式</FieldLabel>
          <Select value={mode} disabled={disabled} onValueChange={(next) => onModeChange(next as McpAuthMode)}>
            <SelectTrigger id={`${id}-mode`} className="w-full" placeholder="选择认证方式" />
            <SelectContent>
              {modes.map((value, i) => (
                <SelectItem key={value} index={i} value={value}>{MODE_LABELS[value]}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
      ) : null}
      {mode === "apiKey" ? (
        <>
          <Field>
            <div className="flex flex-wrap items-baseline justify-between gap-x-2">
              <FieldLabel htmlFor={`${id}-key`}>密钥或访问令牌</FieldLabel>
              {hint.keyPortalUrl ? (
                <a href={hint.keyPortalUrl} target="_blank" rel="noreferrer" className="text-caption underline underline-offset-4">
                  {hint.keyPortalLabel || "获取密钥"}
                </a>
              ) : null}
            </div>
            <Input id={`${id}-key`} type="password" autoComplete="off" value={apiKey}
              onChange={(e) => onKeyChange(e.target.value)}
              placeholder={hasKey ? "已保存，留空不变" : hint.keyPlaceholder} />
            {hint.keyPortalUrl === "https://dashboard.stripe.com/apikeys" ? (
              <FieldDescription>建议使用仅授予所需权限的受限密钥。</FieldDescription>
            ) : null}
          </Field>
          <Advanced defaultOpen={header !== "bearer"}>
            <Field>
              <FieldLabel htmlFor={`${id}-header`}>请求头</FieldLabel>
              <Select value={header} disabled={disabled} onValueChange={(next) => onHeaderChange(next as HeaderPreset)}>
                <SelectTrigger id={`${id}-header`} className="w-full" />
                <SelectContent>
                  {(Object.keys(HEADER_LABELS) as HeaderPreset[]).map((value, i) => (
                    <SelectItem key={value} index={i} value={value}>{HEADER_LABELS[value]}</SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
            {header === "custom" ? (
              <Field>
                <FieldLabel htmlFor={`${id}-header-name`}>请求头名称</FieldLabel>
                <Input id={`${id}-header-name`} value={customHeader}
                  onChange={(e) => onCustomHeaderChange(e.target.value)} placeholder="X-Auth-Token" />
              </Field>
            ) : null}
          </Advanced>
        </>
      ) : mode === "oauth" ? (
        <Advanced open={ownClient} onOpenChange={onOwnClientChange}>
          <p className="text-caption text-muted-foreground">使用自己的 OAuth 应用时填写。</p>
          {redirectUri ? <InputCopy label="回调地址" value={redirectUri} disabled={disabled} /> : null}
          <Field>
            <FieldLabel htmlFor={`${id}-client-id`}>Client ID</FieldLabel>
            <Input id={`${id}-client-id`} value={clientId} autoComplete="off"
              onChange={(e) => onClientIdChange(e.target.value)} />
          </Field>
          <Field>
            <FieldLabel htmlFor={`${id}-client-secret`}>Client Secret</FieldLabel>
            <Input id={`${id}-client-secret`} type="password" autoComplete="off" value={clientSecret}
              onChange={(e) => onClientSecretChange(e.target.value)}
              placeholder={hasClientSecret ? "已保存，留空不变" : "选填"} />
          </Field>
        </Advanced>
      ) : hasKey ? (
        <p className="text-caption text-muted-foreground">保存后将清除原有密钥。</p>
      ) : null}
    </fieldset>
  );
}
