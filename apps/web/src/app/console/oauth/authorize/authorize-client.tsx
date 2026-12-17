"use client";

import { useEffect, useMemo, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { isSafeOAuthRedirectUrl } from "@/lib/safe-url";
import { fetchSpaces, type SpaceItem } from "@/lib/spaces";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";

type AuthorizeInfo = {
  issuer: string;
  client: {
    clientId: string;
    clientName: string;
    registrationType: string;
  };
  redirectUri: string;
  scope: string;
  resource: string | null;
  agent: string | null;
  codeChallengeMethod: string;
};

type Me = {
  user: { id: string; email: string; name?: string | null };
  tenant: { name: string };
};

export default function OauthAuthorizePage() {
  const router = useRouter();
  const params = useSearchParams();
  const [info, setInfo] = useState<AuthorizeInfo | null>(null);
  const [infoError, setInfoError] = useState<string | null>(null);
  const [me, setMe] = useState<Me | null>(null);
  const [busy, setBusy] = useState(false);
  const [spaces, setSpaces] = useState<SpaceItem[]>([]);
  const [spaceId, setSpaceId] = useState("");
  const chooseSpace = !!info && info.resource === `${info.issuer.replace(/\/+$/, "")}/mcp` && !info.agent;
  useEffect(() => {
    if (!chooseSpace || !me) return;
    let active = true;
    void fetchSpaces().then(rows => { if (active) setSpaces(rows); }).catch(err => { if (active) setInfoError(String(err)); });
    return () => { active = false; };
  }, [chooseSpace, me]);

  const query = useMemo(
    () => ({
      client_id: params.get("client_id") ?? "",
      redirect_uri: params.get("redirect_uri") ?? "",
      response_type: params.get("response_type") ?? "code",
      state: params.get("state") ?? "",
      code_challenge: params.get("code_challenge") ?? "",
      code_challenge_method: params.get("code_challenge_method") ?? "S256",
      scope: params.get("scope") ?? "mcp",
      resource: params.get("resource") ?? "",
      agent: params.get("agent") ?? "",
    }),
    [params],
  );

  useEffect(() => {
    const qs = new URLSearchParams();
    for (const [k, v] of Object.entries(query)) {
      if (v) qs.set(k, v);
    }
    void (async () => {
      try {
        const data = await api<AuthorizeInfo>(`/api/oauth/authorize-info?${qs}`);
        setInfo(data);
        setInfoError(null);
      } catch (err) {
        setInfoError(err instanceof Error ? err.message : String(err));
      }
      try {
        setMe(await api<Me>("/api/me"));
      } catch {
        router.replace(
          `/login?next=${encodeURIComponent(window.location.pathname + window.location.search)}`,
        );
      }
    })();
  }, [query]);

  async function approve() {
    setBusy(true);
    try {
      const res = await api<{ redirect: string }>("/api/oauth/consent", {
        method: "POST",
        json: {
          client_id: query.client_id,
          redirect_uri: query.redirect_uri,
          code_challenge: query.code_challenge,
          code_challenge_method: query.code_challenge_method,
          scope: query.scope,
          resource: query.resource || null,
          agent: query.agent || null,
          spaceId: chooseSpace ? spaceId : undefined,
          state: query.state || undefined,
        },
      });
      if (!isSafeOAuthRedirectUrl(res.redirect)) {
        throw new Error("无效的授权回调地址");
      }
      window.location.href = res.redirect;
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
      setBusy(false);
    }
  }

  function deny() {
    if (!info?.redirectUri || !isSafeOAuthRedirectUrl(info.redirectUri)) {
      router.push("/dashboard/spaces");
      return;
    }
    try {
      const url = new URL(info.redirectUri);
      url.searchParams.set("error", "access_denied");
      if (query.state) url.searchParams.set("state", query.state);
      // RFC 9207：http(s) 错误响应带 AS issuer；自定义 scheme 回跳不带（其 origin 为 null）
      if ((url.protocol === "http:" || url.protocol === "https:") && info.issuer) {
        url.searchParams.set("iss", info.issuer);
      }
      const target = url.toString();
      if (!isSafeOAuthRedirectUrl(target)) {
        router.push("/dashboard/spaces");
        return;
      }
      window.location.href = target;
    } catch {
      router.push("/dashboard/spaces");
    }
  }

  return (
    <div className="grid min-h-screen place-items-center bg-background p-6">
      <div className="w-full max-w-[400px] space-y-5">
        <div>
          <h1 className="font-heading text-xl font-semibold tracking-tight sm:text-2xl">授权接入 MCP</h1>
        </div>

        {infoError ? (
          <div className="rounded-md border border-destructive/30 px-3 py-2 text-xs text-destructive">
            {infoError}
          </div>
        ) : null}

        {info ? (
          <div className="space-y-2 rounded-md border px-3 py-3 text-[12px]">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="text-muted-foreground">客户端</span>
              <span className="font-medium">{info.client.clientName}</span>
              <Badge variant="secondary">{info.client.registrationType}</Badge>
            </div>
            <div>
              <div className="text-muted-foreground">回调</div>
              <code className="break-all text-[11px]">{info.redirectUri}</code>
            </div>
            <div className="flex flex-wrap gap-3 text-muted-foreground">
              <span>scope: {info.scope}</span>
              {info.agent ? <span>agent: {info.agent}</span> : null}
            </div>
            {info.resource ? (
              <div>
                <div className="text-muted-foreground">resource</div>
                <code className="break-all text-[11px]">{info.resource}</code>
              </div>
            ) : null}
          </div>
        ) : !infoError ? (
          <div className="text-xs text-muted-foreground">加载授权请求…</div>
        ) : null}

        {me ? (
          <div className="space-y-3">
            <div className="rounded-md border px-3 py-2 text-[12px]">
              已登录为 <span className="font-medium">{me.user.email}</span>
              <span className="text-muted-foreground"> · 团队 {me.tenant.name}</span>
            </div>
            {chooseSpace && <label className="grid gap-1 text-sm">授权空间<select className="rounded-md border bg-background p-2" value={spaceId} onChange={event => setSpaceId(event.target.value)}>
              <option value="">选择空间</option>{spaces.map(space => <option key={space.id} value={space.id}>{space.name}</option>)}
            </select></label>}
            <div className="flex gap-2">
              <Button className="flex-1" disabled={busy || !info || (chooseSpace && !spaceId)} onClick={() => void approve()}>
                {busy ? "授权中…" : "批准接入"}
              </Button>
              <Button variant="outline" disabled={busy} onClick={deny}>
                拒绝
              </Button>
            </div>
          </div>
        ) : (
          <div className="text-xs text-muted-foreground">检查登录状态…</div>
        )}
      </div>
    </div>
  );
}
