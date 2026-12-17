"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { Check, Copy, KeyRound, Loader2 } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { createSpaceKey } from "@/lib/spaces";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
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
  { value: "mcpServers", label: "mcpServers 格式" },
  { value: "servers", label: "servers 格式" },
  { value: "request", label: "请求示例" },
];

function CopyBlock({ title, value }: { title: string; value: string }) {
  const [copied, setCopied] = useState(false);

  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
      toast.success(`${title}已复制`);
    } catch {
      toast.error("复制失败，请手动选择内容");
    }
  }

  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between gap-2">
        <p className="text-xs font-medium text-foreground">{title}</p>
        <Button type="button" size="sm" variant="ghost" className="h-7 px-2" onClick={() => void copy()}>
          {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
          {copied ? "已复制" : "复制"}
        </Button>
      </div>
      <pre className="max-h-72 overflow-auto rounded-xl bg-surface-2 p-3 font-mono text-[11px] leading-relaxed">
        <code>{value}</code>
      </pre>
    </div>
  );
}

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
  const [showAdvanced, setShowAdvanced] = useState(false);
  const [format, setFormat] = useState<FormatId>("mcpServers");
  const [urlCopied, setUrlCopied] = useState(false);
  const [keyCopied, setKeyCopied] = useState(false);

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

  const copyUrl = useCallback(async () => {
    try {
      await navigator.clipboard.writeText(mcpUrl);
      setUrlCopied(true);
    } catch {
      toast.error("复制失败，请手动选择 URL");
    }
  }, [mcpUrl]);

  const mintKey = useCallback(async () => {
    setBusy(true);
    try {
      const result = await createSpaceKey(spaceId, compact ? "onboarding" : "connect");
      setRawKey(result.rawKey);
      setKeyCopied(false);
      onConfigured?.();
      toast.success("访问 Key 已生成，请立即保存");
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setBusy(false);
    }
  }, [spaceId, compact, onConfigured]);

  async function copyKey() {
    if (!rawKey) return;
    try {
      await navigator.clipboard.writeText(rawKey);
      setKeyCopied(true);
    } catch {
      toast.error("复制失败");
    }
  }

  if (loading) {
    return <PageLoading />;
  }

  return (
    <div className={cn("space-y-6", compact && "mx-auto max-w-2xl")}>
      <section aria-labelledby={`mcp-url-${spaceId}`} className="space-y-3">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div>
            <p id={`mcp-url-${spaceId}`} className="text-sm font-medium">MCP URL</p>
            <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
              在支持远程 MCP 的代理或自动化系统中添加此地址。
            </p>
          </div>
          <Button
            type="button"
            size="sm"
            variant="outline"
            onClick={() => setShowAdvanced(true)}
          >
            高级配置与示例
          </Button>
        </div>
        <div className="flex items-center gap-2 rounded-xl bg-surface-2/60 p-2 pl-3 ring-1 ring-border/65">
          <code className="min-w-0 flex-1 select-all overflow-x-auto whitespace-nowrap font-mono text-xs text-foreground sm:text-sm">
            {mcpUrl}
          </code>
          <Button type="button" size="sm" variant="outline" disabled={!mcpUrl} onClick={() => void copyUrl()}>
            {urlCopied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
            {urlCopied ? "已复制" : "复制 URL"}
          </Button>
        </div>
      </section>

      <section className="border-t border-border/70 pt-6" aria-labelledby={`access-key-${spaceId}`}>
        <div className="flex flex-col items-start justify-between gap-3 sm:flex-row sm:items-center">
          <div>
            <p id={`access-key-${spaceId}`} className="text-sm font-medium">访问凭据</p>
            <p className="mt-1 text-xs leading-relaxed text-muted-foreground">
              请求时使用 <code className="font-mono text-foreground">Authorization: Bearer &lt;key&gt;</code>。
            </p>
          </div>
          {!rawKey ? (
            <Button type="button" disabled={busy || disabled} onClick={() => void mintKey()}>
              {busy ? <Loader2 className="animate-spin" /> : <KeyRound className="size-4" />}
              {busy ? "正在生成…" : "生成访问 Key"}
            </Button>
          ) : null}
        </div>

        {rawKey ? (
          <div className="mt-3 rounded-xl bg-surface-2/60 p-3 ring-1 ring-border/65">
            <div className="flex items-center gap-2">
              <code className="min-w-0 flex-1 select-all overflow-x-auto whitespace-nowrap font-mono text-xs">
                {rawKey}
              </code>
              <Button type="button" size="sm" variant="outline" onClick={() => void copyKey()}>
                {keyCopied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                {keyCopied ? "已复制" : "复制 Key"}
              </Button>
            </div>
            <p className="mt-2 text-[11px] leading-relaxed text-muted-foreground">
              这个 Key 只显示一次，但可以随时生成新的。
            </p>
          </div>
        ) : null}
      </section>

      <Dialog open={showAdvanced} onOpenChange={setShowAdvanced}>
        <DialogContent className="sm:max-w-xl">
          <DialogHeader>
            <DialogTitle>高级配置与示例</DialogTitle>
            <DialogDescription>
              选择客户端配置格式复制片段，或查看下方 OAuth 端点。
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4">
            <div className="space-y-1.5">
              <Label htmlFor={`connect-format-${spaceId}`}>配置格式</Label>
              <Select
                value={format}
                onValueChange={(value) => value && setFormat(value as FormatId)}
                items={FORMATS}
              >
                <SelectTrigger
                  id={`connect-format-${spaceId}`}
                  className="w-full sm:w-56"
                  aria-label="配置格式"
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {FORMATS.map((item) => (
                    <SelectItem key={item.value} value={item.value}>
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>

            <CopyBlock
              title={FORMATS.find((item) => item.value === format)?.label ?? "配置"}
              value={snippets[format]}
            />

            {meta?.authorizationServer ? (
              <div className="space-y-2 border-t border-border/60 pt-3">
                <p className="text-xs font-medium text-foreground">OAuth 端点</p>
                <dl className="grid gap-2 break-all rounded-xl bg-surface-2 p-3 font-mono text-[11px]">
                  <div>
                    <dt className="font-sans text-xs text-muted-foreground">Authorization</dt>
                    <dd className="mt-0.5 text-foreground">
                      {meta.authorizationServer.authorization_endpoint}
                    </dd>
                  </div>
                  <div>
                    <dt className="font-sans text-xs text-muted-foreground">Token</dt>
                    <dd className="mt-0.5 text-foreground">
                      {meta.authorizationServer.token_endpoint}
                    </dd>
                  </div>
                  <div>
                    <dt className="font-sans text-xs text-muted-foreground">Protected Resource</dt>
                    <dd className="mt-0.5 text-foreground">
                      {meta.publicBaseUrl}/.well-known/oauth-protected-resource/mcp
                    </dd>
                  </div>
                </dl>
              </div>
            ) : null}
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => setShowAdvanced(false)}>
              关闭
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
