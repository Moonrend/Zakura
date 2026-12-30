"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { KeyRound } from "lucide-react";
import { api } from "@/lib/api";
import { createSpaceKey } from "@/lib/spaces";
import { Button } from "@/components/ui/button";
import { CodeBlock } from "@/components/ui/code-block";
import { Field, FieldLabel } from "@/components/ui/field";
import { InputCopy } from "@/components/ui/input-copy";
import { PageLoading } from "@/components/ui/progress-linear";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { cn } from "@/lib/utils";

type ConnectMeta = {
  publicBaseUrl: string;
  authorizationServer: {
    authorization_endpoint: string;
    token_endpoint: string;
  };
  spaces?: Array<{ id: string; name: string; slug: string; mcpUrl: string }>;
};

type FormatId = "mcpServers" | "servers" | "request";

const FORMATS: Array<{ value: FormatId; label: string }> = [
  { value: "mcpServers", label: "mcpServers" },
  { value: "servers", label: "servers" },
  { value: "request", label: "请求示例" },
];

export type SpaceConnectPanelProps = {
  spaceId: string;
  spaceSlug: string;
  spaceName?: string;
  mcpUrl?: string;
  compact?: boolean;
  onConfigured?: () => void;
  disabled?: boolean;
};

export function SpaceConnectPanel({
  spaceId,
  spaceSlug,
  mcpUrl: mcpUrlProp,
  compact = false,
  onConfigured,
  disabled,
}: SpaceConnectPanelProps) {
  const [mcpUrl, setMcpUrl] = useState(mcpUrlProp ?? "");
  const [meta, setMeta] = useState<ConnectMeta | null>(null);
  const [rawKey, setRawKey] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [format, setFormat] = useState<FormatId>("mcpServers");
  const [mintError, setMintError] = useState("");

  useEffect(() => {
    let cancelled = false;
    void api<ConnectMeta>("/api/connect")
      .catch(() => null)
      .then((connectMeta) => {
        if (cancelled) return;
        setMeta(connectMeta);
        const fromSpaces = connectMeta?.spaces?.find((item) => item.id === spaceId)?.mcpUrl;
        setMcpUrl(mcpUrlProp || fromSpaces || "");
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [spaceId, mcpUrlProp]);

  const serverName = `zakura-${spaceSlug || "space"}`;
  const keyPlaceholder = rawKey || "<access-key>";
  const snippets = useMemo(() => {
    const connection = {
      url: mcpUrl || "…",
      headers: { Authorization: `Bearer ${keyPlaceholder}` },
    };
    return {
      mcpServers: JSON.stringify({ mcpServers: { [serverName]: connection } }, null, 2),
      servers: JSON.stringify(
        { servers: { [serverName]: { type: "http", ...connection } } },
        null,
        2,
      ),
      request: `curl -s ${mcpUrl || "…"} \\\n  -H "Authorization: Bearer ${keyPlaceholder}" \\\n  -H "Content-Type: application/json" \\\n  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list"}'`,
    } satisfies Record<FormatId, string>;
  }, [keyPlaceholder, mcpUrl, serverName]);

  const mintKey = useCallback(async () => {
    setBusy(true);
    setMintError("");
    try {
      const result = await createSpaceKey(spaceId, compact ? "onboarding" : "connect");
      setRawKey(result.rawKey);
      onConfigured?.();
    } catch (error) {
      setMintError(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  }, [spaceId, compact, onConfigured]);

  if (loading) {
    return <PageLoading rows={3} />;
  }

  return (
    <div className={cn("flex min-w-0 flex-col gap-5", compact && "max-w-2xl")}>
      <InputCopy label="MCP URL" value={mcpUrl} disabled={!mcpUrl} className="font-mono" />

      <div className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
          <div className="min-w-0">
            <p className="text-body font-medium">访问 Key</p>
            <p className="text-caption text-muted-foreground">
              请求时使用 <code className="font-mono text-foreground">Authorization: Bearer &lt;key&gt;</code>。
            </p>
          </div>
          {!rawKey ? (
            <Button variant="secondary" size="compact" leadingIcon={KeyRound} loading={busy} disabled={disabled} onClick={() => void mintKey()}>
              生成访问 Key
            </Button>
          ) : null}
        </div>
        {rawKey ? (
          <>
            <InputCopy value={rawKey} variant="button" className="font-mono" />
            <p className="text-caption text-muted-foreground">这个 Key 只显示一次，需要时可以再生成新的。</p>
          </>
        ) : null}
        {mintError ? <p role="alert" className="text-caption text-destructive">{mintError}</p> : null}
      </div>

      <div className="flex flex-col gap-2">
        <Field>
          <FieldLabel htmlFor={`connect-format-${spaceId}`}>客户端配置</FieldLabel>
          <Select value={format} onValueChange={(value) => setFormat(value as FormatId)}>
            <SelectTrigger id={`connect-format-${spaceId}`} aria-label="配置格式" className="w-full sm:w-56" />
            <SelectContent>
              {FORMATS.map((item, index) => (
                <SelectItem key={item.value} index={index} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
        <CodeBlock code={snippets[format]} language={format === "request" ? "bash" : "json"} wrap maxHeight={288} />
      </div>

      {meta?.authorizationServer ? (
        <div className="flex flex-col gap-3">
          <InputCopy label="OAuth Authorization" value={meta.authorizationServer.authorization_endpoint} className="font-mono" />
          <InputCopy label="OAuth Token" value={meta.authorizationServer.token_endpoint} className="font-mono" />
          <InputCopy label="Protected Resource" value={`${meta.publicBaseUrl}/.well-known/oauth-protected-resource/mcp`} className="font-mono" />
        </div>
      ) : null}
    </div>
  );
}
