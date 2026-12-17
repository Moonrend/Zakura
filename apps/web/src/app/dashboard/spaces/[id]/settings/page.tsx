"use client";

import { useParams } from "next/navigation";
import { SettingsHeader, SettingsLinks } from "@/components/settings-shell";

export default function SpaceSettingsPage() {
  const { id } = useParams<{ id: string }>();
  const base = `/dashboard/spaces/${encodeURIComponent(id)}/settings`;
  return (
    <div className="settings-page">
      <SettingsHeader
        title="空间设置"
        description="本空间所有 Agent 共享的能力、安全策略、运行环境与外部接入。"
      />
      <SettingsLinks
        title="配置"
        base={base}
        items={[
          ["mcp", "工具与网页"],
          ["skills", "技能"],
          ["approvals", "安全审批"],
          ["computer", "运行环境"],
          ["connect", "渠道与接入"],
        ]}
      />
    </div>
  );
}
