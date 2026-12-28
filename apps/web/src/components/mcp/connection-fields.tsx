"use client";

import { safeConnectionText } from "@/lib/connection-text";
import { useId } from "react";
import { ChevronDown } from "lucide-react";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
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
  return <p role="alert" className="text-sm leading-5 whitespace-pre-wrap [overflow-wrap:anywhere] text-destructive">{message}</p>;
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
  const labels = { apiKey: "API Key", oauth: "OAuth", none: "无需认证" };
  async function copyRedirect() {
    if (!redirectUri) return;
    try {
      await navigator.clipboard.writeText(redirectUri);
      toast.success("已复制回调地址");
    } catch {
      toast.error("复制失败，请手动复制回调地址");
    }
  }
  return (
    <fieldset disabled={disabled} className="min-w-0 space-y-3">
      <legend className="sr-only">认证方式</legend>
      <div className="flex flex-wrap gap-x-4 gap-y-2">
        {modes.map((value) => (
          <label key={value} className="flex min-h-8 items-center gap-2">
            <input type="radio" name={id} value={value} checked={mode === value}
              onChange={() => onModeChange(value)} className="size-4 accent-foreground" />
            {labels[value]}
          </label>
        ))}
      </div>
      {mode === "apiKey" ? (
        <>
          <div className="grid gap-3 sm:grid-cols-[minmax(0,1fr)_10rem]">
            <div className="min-w-0 space-y-1">
              <div className="flex flex-wrap items-center justify-between gap-x-2">
                <label htmlFor={`${id}-key`}>密钥或访问令牌</label>
                {hint.keyPortalUrl ? (
                  <a href={hint.keyPortalUrl} target="_blank" rel="noreferrer" className="underline underline-offset-4">
                    {hint.keyPortalLabel || "获取密钥"}
                  </a>
                ) : null}
              </div>
              <Input id={`${id}-key`} type="password" autoComplete="off" value={apiKey}
                onChange={(e) => onKeyChange(e.target.value)}
                placeholder={hasKey ? "已保存，留空不变" : hint.keyPlaceholder} />
            </div>
            <label className="flex min-w-0 flex-col gap-1">
              请求头
              <select className="h-8 w-full rounded-[6px] border border-input bg-popover px-2 text-foreground"
                value={header} onChange={(e) => onHeaderChange(e.target.value as HeaderPreset)}>
                <option value="bearer">Bearer</option>
                <option value="x-api-key">X-API-Key</option>
                <option value="custom">自定义</option>
              </select>
            </label>
          </div>
          {header === "custom" ? (
            <label className="block space-y-1">请求头名称
              <Input value={customHeader} onChange={(e) => onCustomHeaderChange(e.target.value)} placeholder="X-Auth-Token" />
            </label>
          ) : null}
          {hint.keyPortalUrl === "https://dashboard.stripe.com/apikeys" ? (
            <p className="text-muted-foreground">建议使用仅授予所需权限的受限密钥。</p>
          ) : null}
        </>
      ) : mode === "oauth" ? (
        <>
          <button type="button" aria-expanded={ownClient} onClick={() => onOwnClientChange(!ownClient)}
            className="flex min-h-8 items-center gap-2 text-muted-foreground hover:text-foreground">
            <ChevronDown aria-hidden className={ownClient ? "size-4 rotate-180" : "size-4"} />
            自备 OAuth 应用
          </button>
          {ownClient ? (
            <>
              {redirectUri ? (
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="min-w-0 flex-1">
                    回调地址
                    <p className="mt-1 break-all text-muted-foreground">{redirectUri}</p>
                  </div>
                  <Button type="button" variant="outline" onClick={copyRedirect}>复制</Button>
                </div>
              ) : null}
              <div className="grid gap-3 sm:grid-cols-2">
                <label className="block min-w-0 space-y-1">Client ID
                  <Input value={clientId} autoComplete="off" onChange={(e) => onClientIdChange(e.target.value)} />
                </label>
                <label className="block min-w-0 space-y-1">Client Secret
                  <Input type="password" autoComplete="off" value={clientSecret}
                    onChange={(e) => onClientSecretChange(e.target.value)}
                    placeholder={hasClientSecret ? "已保存，留空不变" : "选填"} />
                </label>
              </div>
            </>
          ) : null}
        </>
      ) : hasKey ? (
        <p className="text-muted-foreground">保存后将清除原有密钥。</p>
      ) : null}
    </fieldset>
  );
}
