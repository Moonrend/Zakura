"use client";

import { Suspense, useEffect, useState } from "react";
import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { MCP_OAUTH_MESSAGE, broadcastMcpOauthResult } from "@/lib/mcp-oauth";
import { AuthScreen } from "@/components/auth-screen";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";

function CallbackInner() {
  const params = useSearchParams();
  const ok = params.get("ok");
  const error = params.get("error");
  const instanceId = params.get("instanceId");
  const [status, setStatus] = useState<"loading" | "ok" | "error">("loading");
  const [fromPopup, setFromPopup] = useState(false);

  useEffect(() => {
    const hasOpener = typeof window !== "undefined" && !!window.opener;
    setFromPopup(hasOpener);

    if (ok === "1") {
      setStatus("ok");
      broadcastMcpOauthResult({
        type: MCP_OAUTH_MESSAGE,
        ok: true,
        instanceId: instanceId ?? undefined,
      });
      // 弹窗场景：授权成功后自动关闭
      if (hasOpener) {
        setTimeout(() => window.close(), 800);
      }
      return;
    }

    setStatus("error");
    broadcastMcpOauthResult({
      type: MCP_OAUTH_MESSAGE,
      ok: false,
      error: error ?? "unknown",
      instanceId: instanceId ?? undefined,
    });
  }, [ok, error, instanceId]);

  const backHref = instanceId
    ? `/dashboard/mcp/${encodeURIComponent(instanceId)}`
    : "/dashboard/mcp";

  if (status === "loading") {
    return (
      <AuthScreen
        title="正在完成授权"
        description={<span role="status" className="wait-reveal">正在保存 MCP 服务的授权…</span>}
      >
        {null}
      </AuthScreen>
    );
  }

  if (status === "ok") {
    return (
      <AuthScreen
        title="授权成功"
        description={<span role="status">{fromPopup ? "窗口即将关闭。" : "MCP 服务已可以使用。"}</span>}
      >
        {!fromPopup ? (
          <Button className="w-full" render={<Link href={backHref} />}>
            继续
          </Button>
        ) : null}
      </AuthScreen>
    );
  }

  return (
    <AuthScreen title="授权失败" description={<span role="alert">{error ?? "授权未完成，请重试。"}</span>}>
      <div className="grid gap-2">
        <Button className="w-full" render={<Link href={backHref} />}>
          返回
        </Button>
        {fromPopup ? (
          <Button variant="secondary" className="w-full" onClick={() => window.close()}>
            关闭窗口
          </Button>
        ) : null}
      </div>
    </AuthScreen>
  );
}

export default function McpUpstreamOauthCallbackPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <CallbackInner />
    </Suspense>
  );
}
