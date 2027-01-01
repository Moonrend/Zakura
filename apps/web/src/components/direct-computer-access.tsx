"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { toast } from "sonner";
import { usePermissions } from "@/hooks/use-permissions";
import { api } from "@/lib/api";
import { SettingsLoadError, SettingsRow, SettingsSection, switchLabelHidden } from "@/components/settings-shell";
import { Switch } from "@/components/ui/switch";
import { useRunnerEvents } from "@/components/runner-page";

type Access = { nodeId: string; spaceId: string; name: string; online: boolean; enabled: boolean };
type Scope = { nodeId: string; spaceId?: never } | { spaceId: string; nodeId?: never };

export function DirectComputerAccess(scope: Scope) {
  const { can } = usePermissions();
  if (!can("computers.manage")) return null;
  const url = scope.nodeId !== undefined
    ? `/api/runtime-nodes/${encodeURIComponent(scope.nodeId)}/spaces`
    : `/api/spaces/${encodeURIComponent(scope.spaceId)}/direct-computers`;
  return <AccessList key={url} url={url} byDevice={scope.nodeId !== undefined} />;
}

function AccessList({ url, byDevice }: { url: string; byDevice: boolean }) {
  const [rows, setRows] = useState<Access[] | null>(null);
  const [error, setError] = useState("");
  const [saving, setSaving] = useState(false);
  const generation = useRef(0);
  const pending = useRef(false);
  const changes = useRef<BroadcastChannel | null>(null);
  const load = useCallback(async () => {
    if (pending.current) return;
    const current = ++generation.current;
    try {
      const result = await api<Access[]>(url, { cacheTtlMs: false });
      if (current === generation.current) { setRows(result); setError(""); }
    } catch {
      if (current === generation.current) setError("无法读取直连电脑的空间权限");
    }
  }, [url]);
  useEffect(() => {
    void load();
    // Other tabs may show the same switch from the opposite direction.
    // Only signal invalidation. Each tab reads its own authorized list.
    if (typeof BroadcastChannel !== "undefined") {
      const channel = new BroadcastChannel("zakura:direct-computer-access");
      channel.onmessage = load;
      changes.current = channel;
    }
    return () => {
      generation.current++;
      changes.current?.close();
      changes.current = null;
    };
  }, [load]);
  useRunnerEvents(load);

  async function toggle(row: Access) {
    if (pending.current) return;
    pending.current = true;
    generation.current++;
    setSaving(true);
    try {
      const enabled = !row.enabled;
      await api(`/api/spaces/${encodeURIComponent(row.spaceId)}/direct-computers/${encodeURIComponent(row.nodeId)}`, {
        method: "PUT", json: { enabled },
      });
      setRows(current => current?.map(item => item === row ? { ...item, enabled } : item) ?? null);
      changes.current?.postMessage("refresh");
    } catch {
      toast.error("保存空间权限失败，请重试");
    } finally {
      pending.current = false;
      setSaving(false);
      void load();
    }
  }

  return (
    <SettingsSection title={byDevice ? "可使用这台电脑的空间" : "直连电脑"}
      description={byDevice ? "默认对所有空间启用，包括新建空间。关闭后，该空间的终端和桌面会断开，对话改回服务器电脑。" : "已连接的电脑默认启用，可在对话中直接选择。关闭后仅影响当前空间。"}>
      {error ? <SettingsLoadError label="空间权限" error={error} onRetry={load} />
        : !rows ? <p role="status" className="text-caption text-muted-foreground">正在读取权限…</p>
        : rows.length ? rows.map(row => (
          <SettingsRow key={byDevice ? row.spaceId : row.nodeId} label={row.name} description={byDevice ? undefined : row.online ? "在线" : "离线"}>
            <Switch className={switchLabelHidden} label={byDevice ? `允许「${row.name}」使用这台电脑` : `在此空间启用「${row.name}」`}
              checked={row.enabled} disabled={saving} onToggle={() => void toggle(row)} />
          </SettingsRow>
        )) : <p className="text-body text-muted-foreground">{byDevice ? "还没有空间" : <Link className="underline underline-offset-2" href="/dashboard/runners">连接电脑</Link>}</p>}
    </SettingsSection>
  );
}
