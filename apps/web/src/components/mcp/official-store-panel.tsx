"use client";

import { useCallback, useEffect, useState } from "react";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import Link from "next/link";
import { api } from "@/lib/api";
import {
  CURATED_MCP_GROUPS,
  CURATED_OAUTH_MCPS,
  oauthTierBadge,
  type UnifiedMcpConfig,
} from "@/lib/mcp-config";
import { McpServerCard } from "@/components/mcp/server-card";
import { McpInstallDialog } from "@/components/mcp/install-dialog";
import type { McpInstallPhase } from "@/components/mcp/install-flow";

type InstalledRow = {
  id: string;
  name: string;
  slug: string;
  providerId: string;
  endpointUrl?: string | null;
};

function isInstalled(mcp: UnifiedMcpConfig, list: InstalledRow[]) {
  const url = mcp.mcpUrl?.replace(/\/$/, "").toLowerCase();
  return list.some((i) => {
    if (i.name.toLowerCase() === mcp.name.toLowerCase()) return true;
    if (i.slug.toLowerCase().includes(mcp.id)) return true;
    return !!url && (i.endpointUrl ?? "").replace(/\/$/, "").toLowerCase() === url;
  });
}

/** 官方远程 MCP 卡：每卡独立安装对话框 */
function OfficialInstallCard({
  mcp,
  installed,
  onInstalled,
}: {
  mcp: UnifiedMcpConfig;
  installed: boolean;
  onInstalled: (meta: { dialogWasOpen: boolean }) => void;
}) {
  const [open, setOpen] = useState(false);
  const [installPhase, setInstallPhase] = useState<McpInstallPhase>("idle");
  const [installedLocal, setInstalledLocal] = useState(installed);
  const tier = oauthTierBadge(mcp);

  useEffect(() => {
    setInstalledLocal(installed);
  }, [installed]);

  return (
    <>
      <McpServerCard
        server={{
          id: mcp.id,
          title: mcp.name,
          subtitle: mcp.mcpUrl,
          description: mcp.description,
          brandId: mcp.oauth?.providerId ?? mcp.id,
          mcpUrl: mcp.mcpUrl,
          homepage: mcp.docsUrl,
          badges: [
            { label: "远程 MCP", variant: "default" },
            { label: tier.label, variant: tier.variant },
          ],
          repositoryUrl: mcp.repositoryUrl ?? mcp.docsUrl,
          installed: installedLocal,
        }}
        installPhase={installPhase}
        onInstall={() => setOpen(true)}
      />
      <McpInstallDialog
        open={open}
        onOpenChange={setOpen}
        config={mcp}
        onPhaseChange={setInstallPhase}
        onComplete={(_result, meta) => {
          setInstalledLocal(true);
          setInstallPhase("done");
          toast.success(`${mcp.name} 已接入`);
          onInstalled(meta);
        }}
      />
    </>
  );
}

/** 官方精选：仅远程 HTTP MCP（消息平台连接器按 Space 配置） */
export function McpOfficialStorePanel() {
  const router = useRouter();
  const [installed, setInstalled] = useState<InstalledRow[]>([]);

  const refresh = useCallback(async () => {
    try {
      const list = await api<InstalledRow[]>("/api/instances");
      setInstalled(
        list.filter(
          (i) =>
            i.providerId === "generic-mcp" ||
            i.providerId === "stdio-mcp" ||
            i.providerId === "openviking",
        ),
      );
    } catch {
      /* ignore */
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  return (
    <div className="space-y-8">
      <p className="text-xs text-muted-foreground">
        官方精选远程 MCP 服务器。消息平台连接器请前往对应{" "}
        <Link href="/dashboard/spaces" className="text-foreground underline-offset-2 hover:underline">
          Space
        </Link>{" "}
        的「接入」页面配置。
      </p>

      {CURATED_MCP_GROUPS.map((group) => {
        const items = CURATED_OAUTH_MCPS.filter((m) => m.group === group.id);
        if (!items.length) return null;
        return (
          <section key={group.id} className="space-y-3">
            <h2 className="text-sm font-medium">{group.title}</h2>
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
              {items.map((mcp) => (
                <OfficialInstallCard
                  key={mcp.id}
                  mcp={mcp}
                  installed={isInstalled(mcp, installed)}
                  onInstalled={(meta) => {
                    void refresh();
                    if (meta.dialogWasOpen) {
                      router.push("/dashboard/mcp");
                    }
                  }}
                />
              ))}
            </div>
          </section>
        );
      })}
    </div>
  );
}
