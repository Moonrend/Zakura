"use client";

import Link from "next/link";
import { ArrowLeft } from "lucide-react";
import { SettingsHeader } from "@/components/settings-shell";
import { McpImportPanel } from "@/components/mcp/import-panel";
import { Button } from "@/components/ui/button";

export default function McpImportPage() {
  return (
    <div className="settings-page">
      <SettingsHeader
        title="导入 MCP 配置"
        actions={
          <Button
            size="sm"
            variant="outline"
            nativeButton={false}
            render={<Link href="/dashboard/mcp" />}
          >
            <ArrowLeft className="size-3.5" />
            返回 MCP 服务
          </Button>
        }
      />
      <McpImportPanel />
    </div>
  );
}
