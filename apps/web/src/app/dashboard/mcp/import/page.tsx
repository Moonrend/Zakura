"use client";

import { SettingsHeader } from "@/components/settings-shell";
import { McpImportPanel } from "@/components/mcp/import-panel";

export default function McpImportPage() {
  return (
    <div className="settings-page">
      <SettingsHeader title="导入" />
      <McpImportPanel />
    </div>
  );
}
