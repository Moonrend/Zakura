"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { ExternalLink } from "lucide-react";
import {
  connectMeshOauth,
  ensureMeshAclTags,
  fetchMesh,
  startMeshOauth,
  type MeshPayload,
} from "@/lib/network";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import { cn } from "@/lib/utils";

export type TailscaleMeshReady = {
  /** 可用 Tailscale 安装 Runner */
  ready: boolean;
  /** 平台 Headscale：强制组网 */
  platformMode: boolean;
  mesh: MeshPayload | null;
};

type ConnectFormProps = {
  clientId: string;
  clientSecret: string;
  tags: string;
  busy?: boolean;
  onClientIdChange: (v: string) => void;
  onClientSecretChange: (v: string) => void;
  onTagsChange: (v: string) => void;
  onOpenCreateClient: () => void;
  onConnect: () => void;
  /** 紧凑布局（弹窗内） */
  compact?: boolean;
};

/** Tailscale OAuth 连接表单 —— 组网设置页与 Runner 注册共用 */
export function TailscaleOauthConnectForm({
  clientId,
  clientSecret,
  tags,
  busy,
  onClientIdChange,
  onClientSecretChange,
  onTagsChange,
  onOpenCreateClient,
  onConnect,
}: ConnectFormProps) {
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <div className="grid gap-3 sm:grid-cols-2">
        <Field>
          <FieldLabel htmlFor="ts-client-id">Client ID</FieldLabel>
          <Input id="ts-client-id" className="font-mono" value={clientId} autoComplete="off"
            onChange={(e) => onClientIdChange(e.target.value)} />
        </Field>
        <Field>
          <FieldLabel htmlFor="ts-client-secret">Client Secret</FieldLabel>
          <Input id="ts-client-secret" type="password" className="font-mono" value={clientSecret} autoComplete="off"
            onChange={(e) => onClientSecretChange(e.target.value)} />
        </Field>
      </div>
      <Field>
        <FieldLabel htmlFor="ts-tags">设备标签</FieldLabel>
        <Input id="ts-tags" className="font-mono" value={tags} placeholder="tag:zakura"
          onChange={(e) => onTagsChange(e.target.value)} />
        <FieldDescription>与 OAuth Client 的标签一致。</FieldDescription>
      </Field>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" variant="secondary" size="compact" loading={busy}
          disabled={!clientId.trim() || !clientSecret.trim() || !tags.trim()} onClick={onConnect}>
          连接 Tailscale
        </Button>
        <Button type="button" size="compact" variant="ghost" trailingIcon={ExternalLink} onClick={onOpenCreateClient}>
          创建 OAuth Client
        </Button>
      </div>
    </div>
  );
}

type PanelProps = {
  /** 仅在挂载 / 显式刷新时拉 mesh；父级控制是否渲染本组件 = 是否发起请求 */
  onStatusChange?: (status: TailscaleMeshReady) => void;
  onConnected?: (mesh: MeshPayload) => void;
  compact?: boolean;
  className?: string;
};

function deriveReady(mesh: MeshPayload): TailscaleMeshReady {
  const platformMode = mesh.meshProvider === "headscale-platform";
  const oauthConnected = mesh.oauth?.status === "connected";
  const ready = platformMode || Boolean(mesh.connected) || oauthConnected;
  return {
    ready,
    platformMode,
    mesh,
  };
}

/**
 * 按需加载的 Tailscale 组网面板。
 * 仅在组件挂载时请求 /mesh，不走慢的 mesh-status。
 */
export function TailscaleMeshPanel({
  onStatusChange,
  onConnected,
  compact,
  className,
}: PanelProps) {
  const [mesh, setMesh] = useState<MeshPayload | null>(null);
  const [loading, setLoading] = useState(true);
  const [clientId, setClientId] = useState("");
  const [clientSecret, setClientSecret] = useState("");
  const [tags, setTags] = useState("tag:zakura");
  const [busy, setBusy] = useState(false);

  const onStatusChangeRef = useRef(onStatusChange);
  const onConnectedRef = useRef(onConnected);
  onStatusChangeRef.current = onStatusChange;
  onConnectedRef.current = onConnected;

  const emit = useCallback((next: MeshPayload | null) => {
    if (!next) {
      onStatusChangeRef.current?.({
        ready: false,
        platformMode: false,
        mesh: null,
      });
      return;
    }
    onStatusChangeRef.current?.(deriveReady(next));
  }, []);

  const load = useCallback(async () => {
    setLoading(true);
    try {
      const next = await fetchMesh();
      setMesh(next);
      if (next.oauth?.tags?.length) {
        setTags(next.oauth.tags.join(", "));
      }
      emit(next);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
      setMesh(null);
      emit(null);
    } finally {
      setLoading(false);
    }
  }, [emit]);

  useEffect(() => {
    void load();
  }, [load]);

  async function openCreateClient() {
    try {
      const res = await startMeshOauth();
      window.open(res.createClientUrl, "_blank", "noopener,noreferrer");
      toast.message("已打开 Tailscale OAuth 控制台", { description: res.note });
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    }
  }

  async function connect() {
    const tagList = tags
      .split(/[,\s]+/)
      .map((t) => t.trim())
      .filter(Boolean);
    if (!clientId.trim() || !clientSecret.trim()) {
      toast.error("请填写 Client ID / Secret");
      return;
    }
    if (!tagList.length) {
      toast.error("请填写 Tags");
      return;
    }
    setBusy(true);
    try {
      const next = await connectMeshOauth({
        clientId: clientId.trim(),
        clientSecret: clientSecret.trim(),
        tags: tagList,
      });
      setMesh(next);
      setClientSecret("");
      try {
        await ensureMeshAclTags(tagList);
      } catch {
        /* ignore */
      }
      emit(next);
      onConnectedRef.current?.(next);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  if (loading) {
    return (
      <div className={className}>
        <PageLoading />
      </div>
    );
  }

  if (!mesh) {
    return (
      <div className={cn("flex flex-wrap items-center gap-x-4 gap-y-2", className)} role="alert">
        <span className="text-body text-destructive">无法加载组网状态</span>
        <Button type="button" size="compact" variant="secondary" onClick={() => void load()}>重试</Button>
      </div>
    );
  }

  const status = deriveReady(mesh);
  const oauthConnected = mesh.oauth?.status === "connected";

  if (status.platformMode || status.ready || oauthConnected) {
    return (
      <p role="status" className={cn("text-body text-muted-foreground", className)}>
        {status.platformMode ? "平台组网已托管，设备会自动加入。" : `Tailscale 已连接${mesh.oauth?.displayName ? `：${mesh.oauth.displayName}` : ""}`}
      </p>
    );
  }

  return (
    <div className={cn("flex min-w-0 flex-col gap-3", className)}>
      <p className="text-body text-muted-foreground">尚未连接 Tailscale。填写 OAuth Client 后即可组网。</p>
      <TailscaleOauthConnectForm
        compact={compact}
        clientId={clientId}
        clientSecret={clientSecret}
        tags={tags}
        busy={busy}
        onClientIdChange={setClientId}
        onClientSecretChange={setClientSecret}
        onTagsChange={setTags}
        onOpenCreateClient={() => void openCreateClient()}
        onConnect={() => void connect()}
      />
    </div>
  );
}
