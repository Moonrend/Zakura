"use client";

import { useCallback, useEffect, useState } from "react";
import { McpImportPanel } from "@/components/mcp/import-panel";
import { McpInstallDialog } from "@/components/mcp/install-dialog";
import type { McpInstallPhase } from "@/components/mcp/install-flow";
import { SpaceConnectPanel } from "@/components/space-connect-panel";
import {
  OnboardingAdvanced,
  OnboardingNav,
  StepMessage,
} from "@/components/onboarding/onboarding-stepper";
import { ListGroup, ListRow, SettingsSection } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { api } from "@/lib/api";
import {
  CURATED_OAUTH_MCPS,
  type UnifiedMcpConfig,
} from "@/lib/mcp-config";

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
  const [bindError, setBindError] = useState<string | null>(null);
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
    setBindError(null);
    try {
      await onInstalled(instanceIds);
      await refresh();
    } catch (err) {
      setBindError(err instanceof Error ? err.message : String(err));
    } finally {
      setBinding(false);
    }
  }

  const featured = CURATED_OAUTH_MCPS.filter((mcp) => FEATURED_IDS.has(mcp.id));
  const equippedCount = installed.length;

  return (
    <div className="flex flex-1 flex-col gap-8">
      <SettingsSection title="精选服务" plain>
        <div className="flex flex-col gap-2">
          <ListGroup aria-label="精选 MCP 服务">
            {featured.map((mcp) => (
              <FeaturedMcpRow
                key={mcp.id}
                mcp={mcp}
                installed={isInstalled(mcp, installed)}
                disabled={binding || busy}
                onInstalled={(id) => void complete([id])}
              />
            ))}
          </ListGroup>
          {bindError ? <StepMessage>{bindError}</StepMessage> : null}
        </div>
      </SettingsSection>

      <div className="flex flex-col gap-1">
        <OnboardingAdvanced
          label="导入已有配置"
          onOpenChange={(open) => {
            if (open) setImportVisited(true);
          }}
        >
          {importVisited ? (
            <McpImportPanel
              embedded
              isSaaS={isSaaS}
              onComplete={({ instanceIds }) => void complete(instanceIds)}
            />
          ) : null}
        </OnboardingAdvanced>

        {space ? (
          <OnboardingAdvanced>
            <div className="flex flex-col gap-3">
              <p className="text-caption text-muted-foreground">
                配置「{space.name}」的 MCP 网关。
              </p>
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
          </OnboardingAdvanced>
        ) : null}
      </div>

      <OnboardingNav
        disabled={binding || busy}
        onBack={onBack}
        onSkip={equippedCount > 0 ? undefined : onContinue}
        next={{
          label: "下一步",
          disabled: equippedCount === 0,
          loading: binding,
          onClick: onContinue,
        }}
      />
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
  const installing = phase === "creating" || phase === "awaiting_oauth" || phase === "verifying";

  useEffect(() => setInstalledLocal(installed), [installed]);

  return (
    <>
      <ListRow
        title={mcp.name}
        description={mcp.description}
        meta={mcp.oauth?.tier === "C" ? "需要自备凭证" : undefined}
        actions={
          <Button
            variant="secondary"
            size="compact"
            aria-label={`${installedLocal ? "已添加" : "添加"} ${mcp.name}`}
            loading={installing}
            disabled={disabled || installedLocal}
            onClick={() => setOpen(true)}
          >
            {installedLocal ? "已添加" : "添加"}
          </Button>
        }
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
