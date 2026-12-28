"use client";

import { useState, type FormEvent } from "react";
import Link from "next/link";
import { toast } from "sonner";
import { useMe } from "@/components/me-context";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import {
  fetchAuditLogs,
  fetchSecurityPolicy,
  updateSecurityPolicy,
  type NetworkAuditLogDto,
  type NetworkSecurityPolicyDto,
} from "@/lib/network";
import {
  NetworkPage, buttonClass, inputClass, networkMessage, providerNames, useNetworkAdmin, useNetworkData,
} from "../network-ui";

const permissions = [
  ["exposureEnabled", "启用端口转发"],
  ["allowPublicExposure", "允许公网访问"],
  ["allowTcpExposure", "允许 TCP 转发"],
  ["allowDesktopExposure", "允许转发远程桌面和浏览器调试端口"],
  ["agentsCanExpose", "允许 Agent 自行开放端口"],
  ["requireTailscaleForRemoteRunners", "远程 Runner 必须使用 Tailscale"],
] as const;

const limits = [
  ["defaultTtlMinutes", "默认时长（分钟）"],
  ["maxTtlMinutes", "最长时长（分钟）"],
  ["maxActivePerAgent", "每个 Agent 的隧道上限"],
  ["maxActivePerTenant", "团队隧道上限"],
  ["auditRetentionDays", "审计记录保留天数"],
] as const;

type Limit = (typeof limits)[number][0];

function describeEvent(row: NetworkAuditLogDto) {
  switch (row.action) {
    case "security.update": return "修改了安全策略";
    case "mesh.platform.enable": return "启用了平台组网";
    case "provider.update": {
      const name = providerNames.get(row.targetId ?? "");
      return name ? `修改了 ${name} 设置` : "修改了转发通道";
    }
    case "exposure.create": return typeof row.detail?.port === "number"
      ? `开放了端口 ${row.detail.port}` : "创建了隧道";
    case "exposure.stop": return "关闭了隧道";
    default: return row.action;
  }
}

async function recentEvents() {
  const { items } = await fetchAuditLogs({ limit: 30 });
  return items.slice(0, 30);
}

function AuditLog() {
  const me = useMe();
  const { data, feedback } = useNetworkData(recentEvents);
  return (
    <section aria-labelledby="audit-title">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b pb-3">
        <h2 id="audit-title" className="text-xl font-normal">最近操作</h2>
        <Link href="/dashboard/settings/audit" className="underline-offset-4 hover:underline">完整审计日志</Link>
      </div>
      {feedback}
      {data?.length === 0 && <p className="py-4 text-muted-foreground">暂无操作记录</p>}
      {data && data.length > 0 && (
        <ul className="divide-y">
          {data.map((row) => {
            const actor = row.actorId && row.actorId === me.user?.id ? "你"
              : row.actorType === "user" ? "用户" : row.actorType === "agent" ? "Agent" : "系统";
            return (
              <li key={row.id} className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 py-3">
                <span>{actor}{describeEvent(row)}</span>
                <time className="text-muted-foreground tabular-nums" dateTime={row.createdAt}>
                  {new Date(row.createdAt).toLocaleString()}
                </time>
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}

async function loadPolicy() {
  return (await fetchSecurityPolicy()).policy;
}

export default function NetworkSecurityPage() {
  const canManage = useNetworkAdmin();
  const { data: policy, setData: setPolicy, feedback } = useNetworkData(loadPolicy);
  const [draft, setDraft] = useState<Partial<Record<Limit | "deniedPorts", string>>>({});
  const [busy, setBusy] = useState(false);
  const [revision, setRevision] = useState(0);

  async function save(patch: Partial<NetworkSecurityPolicyDto>) {
    if (!policy || !canManage || busy) return;
    setBusy(true);
    try {
      // Switches apply immediately. Keep unsubmitted limit edits out of this request.
      const res = await updateSecurityPolicy({ ...policy, ...patch });
      setPolicy(res.policy);
      if (patch.deniedPorts) setDraft({});
      setRevision((value) => value + 1);
      toast.success("已保存");
    } catch (err) {
      toast.error(networkMessage(err));
    } finally {
      setBusy(false);
    }
  }

  function saveLimits(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!policy) return;
    const values = {} as Record<Limit, number>;
    for (const [key] of limits) values[key] = Number(draft[key] ?? policy[key]);
    if (values.defaultTtlMinutes > values.maxTtlMinutes) {
      toast.error("默认时长不能超过最长时长");
      return;
    }
    const ports = (draft.deniedPorts ?? policy.deniedPorts.join(", ")).split(/[,，\s]+/).filter(Boolean);
    if (ports.some((port) => !/^\d+$/.test(port) || Number(port) < 1 || Number(port) > 65535)) {
      toast.error("端口应为 1 至 65535 的整数，多个端口用逗号分隔");
      return;
    }
    void save({ ...values, deniedPorts: ports.map(Number) });
  }

  return (
    <NetworkPage title="安全策略">
      {feedback}
      {policy && (
        <>
          <section aria-label="网络权限">
            {!canManage && <p className="pb-3 text-muted-foreground">仅管理员可修改安全策略</p>}
            <div className="divide-y border-t">
              {permissions.map(([key, label]) => (
                <div key={key} className="flex items-center justify-between gap-4 py-3">
                  <label htmlFor={key}>{label}</label>
                  <Switch
                    id={key}
                    aria-label={label}
                    checked={policy[key]}
                    disabled={busy || !canManage}
                    onCheckedChange={(value) => void save({ [key]: value })}
                  />
                </div>
              ))}
            </div>
          </section>
          <form onSubmit={saveLimits}>
            <div className="flex flex-wrap items-center justify-between gap-2 border-b pb-3">
              <h2 className="text-xl font-normal">使用限制</h2>
              {canManage && (
                <Button type="submit" className={buttonClass} disabled={busy || !Object.keys(draft).length}>
                  保存
                </Button>
              )}
            </div>
            <div className="divide-y">
              {limits.map(([key, label]) => (
                <div key={key} className="flex items-center justify-between gap-4 py-2">
                  <label htmlFor={key}>{label}</label>
                  <Input
                    id={key}
                    className={`${inputClass} w-24 shrink-0 tabular-nums`}
                    type="number"
                    min={1}
                    required
                    disabled={busy || !canManage}
                    value={draft[key] ?? policy[key]}
                    onChange={(event) => setDraft({ ...draft, [key]: event.target.value })}
                  />
                </div>
              ))}
              <div className="grid gap-2 py-3">
                <label htmlFor="deniedPorts">禁止转发的端口（逗号分隔）</label>
                <Input
                  id="deniedPorts"
                  className={inputClass}
                  disabled={busy || !canManage}
                  value={draft.deniedPorts ?? policy.deniedPorts.join(", ")}
                  onChange={(event) => setDraft({ ...draft, deniedPorts: event.target.value })}
                />
              </div>
            </div>
          </form>
        </>
      )}
      {canManage && <AuditLog key={revision} />}
    </NetworkPage>
  );
}
