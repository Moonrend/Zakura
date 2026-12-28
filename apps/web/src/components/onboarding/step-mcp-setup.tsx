"use client";

import { SettingsSection } from "@/components/settings-shell";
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
  isSaaS: boolean;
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
  isSaaS,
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
  const [importVisited, setImportVisited] = useState(false);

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
    <div className="space-y-6">
      <p className="text-sm text-muted-foreground">添加后，「{space?.name ?? "默认空间"}」将获得工具使用权限。</p>
      <Tabs
        defaultValue="featured"
        className="space-y-4"
        onValueChange={(value) => {
          if (value === "upstream") setImportVisited(true);
        }}
      >
        <TabsList variant="line" className="max-w-full gap-1 p-0 group-data-horizontal/tabs:h-10">
          <TabsTrigger value="featured">精选服务</TabsTrigger>
          <TabsTrigger value="upstream">导入配置</TabsTrigger>
        </TabsList>

        <TabsContent value="featured" className="mt-0">
          <SettingsSection contentClassName="space-y-1">
            {featured.map((mcp) => (
              <FeaturedMcpRow
                key={mcp.id}
                mcp={mcp}
                installed={isInstalled(mcp, installed)}
                disabled={binding || busy}
                onInstalled={(id) => void complete([id])}
              />
            ))}
          </SettingsSection>
        </TabsContent>

        <TabsContent value="upstream" keepMounted={importVisited} className="mt-0">
          <McpImportPanel
            embedded
            isSaaS={isSaaS}
            onComplete={({ instanceIds }) => void complete(instanceIds)}
          />
        </TabsContent>
      </Tabs>

      {space ? (
        <SettingsSection>
          <button
            type="button"
            aria-expanded={gatewayOpen}
            onClick={() => setGatewayOpen((v) => !v)}
            className="flex w-full items-center justify-between gap-3 rounded-lg px-2 py-3 text-left transition-colors hover:bg-hover"
          >
            <span className="min-w-0 text-sm">配置 {space.name} 的 MCP 网关</span>
            <ChevronDown
              className={cn(
                "size-4 shrink-0 text-muted-foreground transition-transform duration-200 ease-fluid",
                gatewayOpen && "rotate-180",
              )}
            />
          </button>

          <div className="disclosure" inert={!gatewayOpen} data-open={gatewayOpen ? "" : undefined}>
            <div className="disclosure-inner">
              <div className="pt-3">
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
        </SettingsSection>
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
          {equippedCount > 0 ? "下一步" : "跳过此步"}
          {!binding ? <ArrowRight className="size-4" /> : null}
        </Button>
      </div>
    </div>
  );
}

function FeaturedMcpRow({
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
  const installing = phase === "creating" || phase === "awaiting_oauth" || phase === "verifying";

  useEffect(() => setInstalledLocal(installed), [installed]);

  return (
    <>
      <div className="flex items-center justify-between gap-4 py-3 text-sm">
        <div className="min-w-0">
          <p>{mcp.name}<span className="ml-2 text-xs text-muted-foreground">{tier.label}</span></p>
          {mcp.description && <p className="mt-1 text-muted-foreground">{mcp.description}</p>}
        </div>
        <Button
          variant="outline"
          aria-label={`${installedLocal ? "已添加" : "添加"} ${mcp.name}`}
          disabled={disabled || installing || installedLocal}
          onClick={() => setOpen(true)}
        >
          {installedLocal ? "已添加" : installing ? "添加中…" : "添加"}
        </Button>
      </div>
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
