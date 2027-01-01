"use client";

import { useEffect, useMemo, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { api } from "@/lib/api";
import { isSafeOAuthRedirectUrl } from "@/lib/safe-url";
import { fetchSpaces, type SpaceItem } from "@/lib/spaces";
import { AuthField, AuthMessage, AuthPending, AuthScreen } from "@/components/auth-screen";
import { Button } from "@/components/ui/button";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";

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
  const params = useSearchParams();
  return <AuthorizeRequest key={params.toString()} params={params} />;
}

function AuthorizeRequest({ params }: { params: ReturnType<typeof useSearchParams> }) {
  const router = useRouter();
  const [info, setInfo] = useState<AuthorizeInfo | null>(null);
  const [infoError, setInfoError] = useState<string | null>(null);
  const [me, setMe] = useState<Me | null>(null);
  const [busy, setBusy] = useState(false);
  const [approveError, setApproveError] = useState<string | null>(null);
  const [spaces, setSpaces] = useState<SpaceItem[] | null>(null);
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
    if (!info || infoError) return;
    setBusy(true);
    setApproveError(null);
    try {
      const res = await api<{ redirect: string }>("/api/oauth/consent", {
        method: "POST",
        json: {
          client_id: query.client_id,
          redirect_uri: query.redirect_uri,
          code_challenge: query.code_challenge,
          code_challenge_method: query.code_challenge_method,
          // Submit exactly the permissions displayed on the consent screen.
          scope: info.scope,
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
      setApproveError(err instanceof Error ? err.message : String(err));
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

  const loading = !infoError && (!info || !me || (chooseSpace && !spaces));
  const noSpaces = !!me && chooseSpace && !!spaces && spaces.length === 0;
  const description = info ? (
    <>
      <bdi className="text-foreground">{info.client.clientName}</bdi>
      {info.client.registrationType === "dynamic" ? "（动态注册）" : ""}
      {" "}请求访问你的账号。
    </>
  ) : undefined;

  return (
    <AuthScreen title="授权接入 MCP" description={description}>
      <div className="grid gap-6">
        {infoError ? <AuthMessage>{infoError}</AuthMessage> : null}
        {loading ? <AuthPending label="正在加载授权请求" /> : null}
        {!loading && info ? (
          <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-6 gap-y-3 [&_dt]:text-muted-foreground">
            {me ? (
              <>
                <dt>账号</dt>
                <dd>
                  {me.user.email}
                  <span className="block text-muted-foreground">{me.tenant.name}</span>
                </dd>
              </>
            ) : null}
            <dt>权限</dt>
            <dd>{info.scope}</dd>
            {info.agent ? <><dt>助手</dt><dd>{info.agent}</dd></> : null}
            {info.resource ? <><dt>资源</dt><dd><bdi dir="ltr">{info.resource}</bdi></dd></> : null}
            <dt>回调地址</dt>
            <dd><bdi dir="ltr">{info.redirectUri}</bdi></dd>
          </dl>
        ) : null}
        {me && chooseSpace && spaces && spaces.length > 0 ? (
          <AuthField label="授权空间" htmlFor="oauth-space">
            <Select value={spaceId} onValueChange={setSpaceId}>
              <SelectTrigger id="oauth-space" className="w-full" placeholder="选择空间" />
              <SelectContent>
                {spaces.map((space, index) => (
                  <SelectItem key={space.id} index={index} value={space.id}>
                    {space.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </AuthField>
        ) : null}
        {noSpaces ? <AuthMessage>没有可授权的空间，请联系管理员。</AuthMessage> : null}
        {me ? (
          <div className="grid gap-4">
            <div className="grid grid-cols-2 gap-2">
              <Button variant="secondary" disabled={busy} onClick={deny}>
                拒绝
              </Button>
              {infoError ? (
                <Button onClick={() => window.location.reload()}>重试</Button>
              ) : (
                <Button
                  loading={busy}
                  disabled={!info || loading || noSpaces || (chooseSpace && !spaceId)}
                  onClick={() => void approve()}
                >
                  允许
                </Button>
              )}
            </div>
            {approveError ? <AuthMessage>{approveError}</AuthMessage> : null}
          </div>
        ) : null}
      </div>
    </AuthScreen>
  );
}
