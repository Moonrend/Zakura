"use client";

import { useCallback, useEffect, useState } from "react";
import {
  ArrowLeft,
  ArrowRight,
  ChevronDown,
  Loader2,
} from "lucide-react";
import { toast } from "sonner";
import { McpImportPanel } from "@/components/mcp/import-panel";
import { McpInstallDialog } from "@/components/mcp/install-dialog";
import type { McpInstallPhase } from "@/components/mcp/install-flow";
import { McpServerCard } from "@/components/mcp/server-card";
import { SettingsHeader } from "@/components/settings-shell";
import { SpaceConnectPanel } from "@/components/space-connect-panel";
import { Button } from "@/components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { api } from "@/lib/api";
import {
  CURATED_OAUTH_MCPS,
  oauthTierBadge,
  type UnifiedMcpConfig,
} from "@/lib/mcp-config";
import { cn } from "@/lib/utils";

type InstalledRow = {
  id: string;
  name: string;
  slug: string;
  endpointUrl?: string | null;
};

type OnboardingSpace = {
  id: string;
  name: string;
  slug: string;
  mcpUrl: string;
};

type Props = {
  space: OnboardingSpace | null;
  highlightGateway?: boolean;
  isSaaS?: boolean;
  busy?: boolean;
  onBack: () => void;
  onContinue: () => void;
  onInstalled: (instanceIds: string[]) => Promise<void> | void;
  onGatewayConfigured?: () => void;
  onSummaryChange?: (names: string[]) => void;
};

const FEATURED_IDS = new Set([
  "context7",
  "github",
  "notion",
  "linear",
  "figma",
  "cloudflare",
]);

function isInstalled(mcp: UnifiedMcpConfig, list: InstalledRow[]) {
  const url = mcp.mcpUrl?.replace(/\/$/, "").toLowerCase();
  return list.some((instance) => {
    if (instance.name.toLowerCase() === mcp.name.toLowerCase()) return true;
    if (instance.slug.toLowerCase().includes(mcp.id)) return true;
    return Boolean(
      url && instance.endpointUrl?.replace(/\/$/, "").toLowerCase() === url,
    );
  });
}

export function StepMcpSetup({
  space,
  highlightGateway = false,
  isSaaS = false,
  busy,
  onBack,
  onContinue,
  onInstalled,
  onGatewayConfigured,
  onSummaryChange,
}: Props) {
  const [installed, setInstalled] = useState<InstalledRow[]>([]);
  const [binding, setBinding] = useState(false);
  const [gatewayOpen, setGatewayOpen] = useState(false);

  const refresh = useCallback(async () => {
    try {
      const rows = await api<InstalledRow[]>("/api/instances", {
        cacheTtlMs: false,
      });
      setInstalled(rows);
      onSummaryChange?.(rows.map((r) => r.name));
    } catch {
      /* 页面仍可展示目录 */
    }
  }, [onSummaryChange]);

  useEffect(() => {
    void refresh();
  }, [refresh]);

  async function complete(instanceIds: string[]) {
    setBinding(true);
    try {
      await onInstalled(instanceIds);
      await refresh();
      toast.success("MCP 工具已添加到空间");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBinding(false);
    }
  }

  const featured = CURATED_OAUTH_MCPS.filter((mcp) => FEATURED_IDS.has(mcp.id));
  const equippedCount = installed.length;

  return (
    <div className="mx-auto w-full max-w-2xl space-y-6">
      <SettingsHeader
        title="装配 MCP 工具"
        description="连接文档检索、代码仓库或协作服务，安装后自动授权给默认空间。"
      />

      <Tabs defaultValue="featured" className="space-y-3.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <TabsList>
            <TabsTrigger value="featured">精选服务</TabsTrigger>
            <TabsTrigger value="upstream">导入配置</TabsTrigger>
          </TabsList>

          <span className="text-xs tabular-nums text-muted-foreground">
            {equippedCount > 0 ? `已添加 ${equippedCount} 项` : "可选步骤"}
          </span>
        </div>

        <TabsContent value="featured" className="mt-0">
          <div className="grid gap-2.5 sm:grid-cols-2">
            {featured.map((mcp) => (
              <FeaturedMcpCard
                key={mcp.id}
                mcp={mcp}
                installed={isInstalled(mcp, installed)}
                disabled={binding || busy}
                onInstalled={(id) => void complete([id])}
              />
            ))}
          </div>
        </TabsContent>

        <TabsContent value="upstream" className="mt-0">
          <section className="rounded-2xl bg-card p-4 shadow-surface-2 sm:p-5">
            <McpImportPanel
              embedded
              isSaaS={isSaaS}
              onComplete={({ instanceIds }) => void complete(instanceIds)}
            />
          </section>
        </TabsContent>
      </Tabs>

      {space ? (
        <section className="overflow-hidden rounded-2xl bg-card shadow-surface-2">
          <button
            type="button"
            aria-expanded={gatewayOpen}
            onClick={() => setGatewayOpen((v) => !v)}
            className="flex w-full items-center justify-between gap-3 px-4 py-3 text-left transition-colors hover:bg-hover sm:px-5"
          >
            <span className="min-w-0 truncate text-xs text-muted-foreground sm:text-[13px]">
              <span className="font-medium text-foreground">
                将 {space.name} 暴露为标准 MCP 网关
              </span>
              {highlightGateway ? " · 无需配置模型即可接入 Cursor / Claude" : " · 供外部客户端调用"}
            </span>
            <ChevronDown
              className={cn(
                "size-4 shrink-0 text-muted-foreground transition-transform duration-200 ease-fluid",
                gatewayOpen && "rotate-180",
              )}
            />
          </button>

          <div className="disclosure" data-open={gatewayOpen ? "" : undefined}>
            <div className="disclosure-inner">
              <div className="border-t border-border/60 p-4 sm:p-5">
                <SpaceConnectPanel
                  spaceId={space.id}
                  spaceSlug={space.slug}
                  spaceName={space.name}
                  mcpUrl={space.mcpUrl}
                  compact
                  disabled={binding || busy}
                  onConfigured={onGatewayConfigured}
                />
              </div>
            </div>
          </div>
        </section>
      ) : null}

      <div className="flex flex-wrap items-center justify-between gap-3 pt-1">
        <Button
          type="button"
          variant="ghost"
          disabled={binding || busy}
          onClick={onBack}
        >
          <ArrowLeft className="size-4" />
          上一步
        </Button>

        <Button
          type="button"
          disabled={binding || busy}
          onClick={onContinue}
        >
          {binding ? <Loader2 className="animate-spin" /> : null}
          {equippedCount > 0 ? "下一步：电脑环境" : "跳过，配置电脑"}
          {!binding ? <ArrowRight className="size-4" /> : null}
        </Button>
      </div>
    </div>
  );
}

function FeaturedMcpCard({
  mcp,
  installed,
  disabled,
  onInstalled,
}: {
  mcp: UnifiedMcpConfig;
  installed: boolean;
  disabled?: boolean;
  onInstalled: (instanceId: string) => void;
}) {
  const [open, setOpen] = useState(false);
  const [phase, setPhase] = useState<McpInstallPhase>("idle");
  const [installedLocal, setInstalledLocal] = useState(installed);
  const tier = oauthTierBadge(mcp);

  useEffect(() => setInstalledLocal(installed), [installed]);

  return (
    <>
      <McpServerCard
        server={{
          id: mcp.id,
          title: mcp.name,
          description: mcp.description,
          subtitle: mcp.mcpUrl,
          brandId: mcp.oauth?.providerId ?? mcp.id,
          mcpUrl: mcp.mcpUrl,
          homepage: mcp.docsUrl,
          badges: [{ label: tier.label, variant: tier.variant }],
          installed: installedLocal,
        }}
        busy={disabled}
        installPhase={phase}
        installLabel="添加"
        onInstall={() => setOpen(true)}
      />
      <McpInstallDialog
        open={open}
        onOpenChange={setOpen}
        config={mcp}
        onPhaseChange={setPhase}
        onComplete={(result) => {
          setInstalledLocal(true);
          onInstalled(result.instanceId);
        }}
      />
    </>
  );
}
