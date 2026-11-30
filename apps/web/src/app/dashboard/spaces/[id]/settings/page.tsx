"use client";

import { useParams } from "next/navigation";
import { SettingsHeader, SettingsLinks } from "@/components/settings-shell";

export default function SpaceSettingsPage() {
  const { id } = useParams<{ id: string }>();
  const base = `/dashboard/spaces/${encodeURIComponent(id)}/settings`;
  return <div className="settings-page">
    <SettingsHeader title="空间设置" />
    <SettingsLinks title="运行环境" base={base} items={[["computers", "电脑"], ["disks", "数据盘"], ["projects", "项目"], ["acp", "ACP"]]} />
    <SettingsLinks title="模型与工具" base={base} items={[["gateway", "AI 网关"], ["mcp", "MCP 工具"], ["skills", "技能"], ["web", "网页访问"]]} />
    <SettingsLinks title="接入与权限" base={base} items={[["connect", "客户端接入"], ["platforms", "平台集成"], ["approvals", "审批"], ["automation", "自动化"], ["tool-calls", "工具调用记录"]]} />
  </div>;
}
