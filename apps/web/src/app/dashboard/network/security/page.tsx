"use client";

import { useState, type FormEvent } from "react";
import Link from "next/link";
import { useMe } from "@/components/me-context";
import { SettingsFooter, SettingsRow, SettingsSaveIndicator, SettingsSection, switchLabelHidden } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Table, TableBody, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import type { SaveStatus } from "@/hooks/use-auto-save";
import {
  fetchAuditLogs,
  fetchSecurityPolicy,
  updateSecurityPolicy,
  type NetworkAuditLogDto,
  type NetworkSecurityPolicyDto,
} from "@/lib/network";
import { NetworkPage, networkMessage, providerNames, useNetworkAdmin, useNetworkData } from "../network-ui";
import { permissionNeededText } from "@/lib/permissions";

const permissions = [
  ["exposureEnabled", "启用端口转发", "允许把工作区里的端口转发出去。"],
  ["allowPublicExposure", "允许公网访问", "关闭时，转发的端口只能在私网访问。"],
  ["allowTcpExposure", "允许 TCP 转发", "除 HTTP 外，也可以转发任意 TCP 端口。"],
  ["allowDesktopExposure", "允许转发远程桌面和浏览器调试端口", "这些端口可以直接控制工作区。"],
  ["agentsCanExpose", "允许 Agent 自行开放端口", "Agent 无需成员操作即可创建隧道。"],
  ["requireTailscaleForRemoteRunners", "远程设备必须使用 Tailscale", "远程设备只能通过 Tailscale 连接服务器。"],
] as const;

const limits = [
  ["defaultTtlMinutes", "默认时长", "新隧道保持打开的分钟数。"],
  ["maxTtlMinutes", "最长时长", "隧道最多保持打开的分钟数。"],
  ["maxActivePerAgent", "每个 Agent 的隧道上限", "同时打开的隧道数。"],
  ["maxActivePerTenant", "团队隧道上限", "整个团队同时打开的隧道数。"],
  ["auditRetentionDays", "审计记录保留天数", "超过天数的网络操作记录会被清理。"],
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
  const { data, feedback } = useNetworkData(recentEvents, "最近操作");
  return (
    <SettingsSection id="audit-title" title="最近操作" plain action={
      <Button variant="tertiary" size="compact" render={<Link href="/dashboard/settings/audit" />}>完整审计日志</Button>
    }>
      {feedback ?? (data && (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>操作</TableHead>
              <TableHead className="w-48">时间</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {data.length ? data.map((row, index) => {
              const actor = row.actorId && row.actorId === me.user?.id ? "你"
                : row.actorType === "user" ? "用户" : row.actorType === "agent" ? "Agent" : "系统";
              return (
                <TableRow key={row.id} index={index}>
                  <TableCell className="text-foreground wrap-anywhere">{actor}{describeEvent(row)}</TableCell>
                  <TableCell className="tabular-nums">
                    <time dateTime={row.createdAt}>{new Date(row.createdAt).toLocaleString()}</time>
                  </TableCell>
                </TableRow>
              );
            }) : <TableEmpty columns={2} title="暂无操作记录" rows={2} />}
          </TableBody>
        </Table>
      ))}
    </SettingsSection>
  );
}

async function loadPolicy() {
  return (await fetchSecurityPolicy()).policy;
}

export default function NetworkSecurityPage() {
  const canManage = useNetworkAdmin();
  const { data: policy, setData: setPolicy, feedback } = useNetworkData(loadPolicy, "安全策略");
  const [draft, setDraft] = useState<Partial<Record<Limit | "deniedPorts", string>>>({});
  const [busy, setBusy] = useState(false);
  const [savingLimits, setSavingLimits] = useState(false);
  const [status, setStatus] = useState<SaveStatus>("idle");
  const [saveError, setSaveError] = useState("");
  const [limitError, setLimitError] = useState("");
  const [revision, setRevision] = useState(0);

  async function save(patch: Partial<NetworkSecurityPolicyDto>) {
    if (!policy || !canManage || busy) return;
    setBusy(true);
    setSavingLimits(!!patch.deniedPorts);
    setStatus("saving");
    setSaveError("");
    try {
      // Switches apply immediately. Keep unsubmitted limit edits out of this request.
      const res = await updateSecurityPolicy({ ...policy, ...patch });
      setPolicy(res.policy);
      if (patch.deniedPorts) setDraft({});
      setRevision((value) => value + 1);
      setStatus("saved");
    } catch (err) {
      setSaveError(networkMessage(err));
      setStatus("error");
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
      setLimitError("默认时长不能超过最长时长");
      return;
    }
    const ports = (draft.deniedPorts ?? policy.deniedPorts.join(", ")).split(/[,，\s]+/).filter(Boolean);
    if (ports.some((port) => !/^\d+$/.test(port) || Number(port) < 1 || Number(port) > 65535)) {
      setLimitError("端口应为 1 至 65535 的整数，多个端口用逗号分隔");
      return;
    }
    setLimitError("");
    void save({ ...values, deniedPorts: ports.map(Number) });
  }

  return (
    <NetworkPage title="安全策略"
      description={canManage ? "控制团队可以如何把端口暴露出去。" : permissionNeededText("network.manage")}
      actions={<SettingsSaveIndicator status={status} error={saveError} />}>
      {feedback}
      {policy && (
        <>
          <SettingsSection title="权限">
            {permissions.map(([key, label, description]) => (
              <SettingsRow key={key} label={label} description={description}>
                <Switch label={label} className={switchLabelHidden} checked={policy[key]} disabled={busy || !canManage}
                  onToggle={() => void save({ [key]: !policy[key] })} />
              </SettingsRow>
            ))}
          </SettingsSection>
          <form onSubmit={saveLimits}>
            <SettingsSection title="使用限制">
              {limits.map(([key, label, description]) => (
                <SettingsRow key={key} label={label} description={description} htmlFor={key}>
                  <Input id={key} size="compact" className="w-24 tabular-nums" type="number" min={1} required
                    disabled={busy || !canManage} value={draft[key] ?? policy[key]}
                    onChange={(event) => setDraft({ ...draft, [key]: event.target.value })} />
                </SettingsRow>
              ))}
              <SettingsRow label="禁止转发的端口" description="这些端口不能被转发，多个用逗号分隔。" htmlFor="deniedPorts">
                <Input id="deniedPorts" size="compact" className="w-56 max-w-full tabular-nums" disabled={busy || !canManage}
                  value={draft.deniedPorts ?? policy.deniedPorts.join(", ")}
                  onChange={(event) => setDraft({ ...draft, deniedPorts: event.target.value })} />
              </SettingsRow>
              {canManage && (
                <SettingsFooter>
                  {limitError && <span role="alert" className="mr-auto text-body text-destructive">{limitError}</span>}
                  <Button type="submit" size="compact" loading={busy && savingLimits} disabled={busy || !Object.keys(draft).length}>保存</Button>
                </SettingsFooter>
              )}
            </SettingsSection>
          </form>
        </>
      )}
      {canManage && <AuditLog key={revision} />}
    </NetworkPage>
  );
}
