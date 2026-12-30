"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useEffect, useRef, useState } from "react";
import { createPortal } from "react-dom";
import {
  type StoreInstallPreview,
  type StoreServerLike,
  type UnifiedMcpConfig,
} from "@/lib/mcp-config";
import {
  McpInstallFlow,
  type McpInstallPhase,
  type McpTargetScope,
} from "@/components/mcp/install-flow";
import type { SpaceItem } from "@/lib/spaces";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { RadioGroup, RadioItem } from "@/components/ui/radio-group";
import { PageLoading } from "@/components/ui/progress-linear";
import { cn } from "@/lib/utils";

export type InstallResult = {
  instanceId: string;
  slug: string;
  authRequired?: boolean;
};

type McpInstallDialogProps = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  /** 已解析的统一配置；加载中可为 null */
  config: UnifiedMcpConfig | null;
  /** 商店多方案时展示选择器 */
  previewOptions?: StoreInstallPreview[];
  storeServer?: StoreServerLike | null;
  onSelectPreview?: (option: StoreInstallPreview) => void;
  loading?: boolean;
  /** dialogWasOpen：完成时弹窗是否仍打开；关闭则不应跳转 */
  onComplete?: (result: InstallResult, meta: { dialogWasOpen: boolean }) => void;
  onPhaseChange?: (phase: McpInstallPhase) => void;
  title?: string;
  description?: string;
  targetScope?: McpTargetScope;
  spaces?: SpaceItem[];
};

function isBusyPhase(phase: McpInstallPhase) {
  return (
    phase === "creating" ||
    phase === "awaiting_oauth" ||
    phase === "verifying"
  );
}

/**
 * 统一安装对话框。
 * 安装进行中即使关闭弹窗也会保活 Flow（卡片继续显示进度）；
 * 仅当完成时弹窗仍打开才建议跳转详情页。
 */
export function McpInstallDialog({
  open,
  onOpenChange,
  config,
  previewOptions = [],
  storeServer,
  onSelectPreview,
  loading,
  onComplete,
  onPhaseChange,
  title,
  description,
  targetScope,
  spaces,
}: McpInstallDialogProps) {
  const [phase, setPhase] = useState<McpInstallPhase>("idle");
  const openRef = useRef(open);
  openRef.current = open;

  const selectedId = config?.storeMeta
    ? `${config.storeMeta.prefer}:${config.storeMeta.packageIndex ?? ""}:${config.storeMeta.remoteUrl ?? ""}`
    : config?.id;

  // 切换 MCP / 方案时重置阶段
  useEffect(() => {
    setPhase("idle");
  }, [selectedId]);

  const busy = isBusyPhase(phase);
  // 安装中 / 出错待重试：保持 Dialog 树挂载，避免关闭后中断请求或丢失错误态
  const dialogMounted = open || busy || phase === "error";
  const showChrome = open;
  // Closed while installing: still mounted so the flow keeps going, but not shown.
  const hiddenAlive = dialogMounted && !showChrome;
  const [layer, setLayer] = useState<HTMLDivElement | null>(null);

  const headerTitle = title ?? (config ? `安装 ${config.name}` : "安装 MCP");
  const headerDesc = description?.trim() || null;

  const visiblePreviewOptions =
    targetScope?.kind === "tenant"
      ? previewOptions.filter((o) => o.prefer === "http")
      : previewOptions;
  const hasPreviewPicker = visiblePreviewOptions.length > 1 && !!storeServer && !!onSelectPreview;
  const targetScopeKey = targetScope
    ? targetScope.kind === "tenant"
      ? "tenant"
      : targetScope.kind === "space"
        ? `space:${targetScope.spaceId}`
        : `agent:${targetScope.agentId}`
    : "picker";

  function handleOpenChange(next: boolean) {
    if (!next && busy) {
      // 用户关闭：隐藏 UI，但保持挂载继续安装
      onOpenChange(false);
      return;
    }
    if (!next && phase === "error") {
      setPhase("idle");
      onPhaseChange?.("idle");
    }
    onOpenChange(next);
  }

  function handlePhaseChange(next: McpInstallPhase) {
    setPhase(next);
    onPhaseChange?.(next);
    if (next === "awaiting_oauth" || next === "error") {
      onOpenChange(true);
    }
  }

  const showPicker = showChrome && hasPreviewPicker && (phase === "idle" || phase === "error" || phase === "creating");
  const activeOption = config
    ? visiblePreviewOptions.find((opt) =>
        config.storeMeta?.prefer === opt.prefer &&
        (opt.prefer === "http"
          ? config.storeMeta.remoteUrl === opt.remoteUrl
          : config.storeMeta.packageIndex === opt.packageIndex))
    : undefined;

  return (
    <>
      {/* The dialog renders into its own layer so an install that keeps running
          after the user closes it can stay mounted while invisible and inert. */}
      {createPortal(
        <div
          ref={setLayer}
          inert={hiddenAlive || undefined}
          className={cn(
            "pointer-events-none fixed inset-0 z-50",
            hiddenAlive ? "invisible" : "[&>*]:pointer-events-auto",
          )}
        />,
        document.body,
      )}
      {layer ? (
        <Dialog open={dialogMounted} modal={showChrome} onOpenChange={handleOpenChange}>
          <DialogContent
            container={layer}
            size="lg"
            showCloseButton={showChrome}
            className="max-h-[calc(100dvh-2rem)] min-w-0 overflow-y-auto wrap-anywhere"
          >
            <DialogHeader className="min-w-0 pr-8">
              <DialogTitle>{headerTitle}</DialogTitle>
              {headerDesc ? <DialogDescription>{headerDesc}</DialogDescription> : null}
            </DialogHeader>

            {loading || !config ? (
              showChrome ? <PageLoading /> : null
            ) : (
              <div className="flex min-w-0 flex-col gap-6">
                {showPicker ? (
                  <div className="flex min-w-0 flex-col gap-2">
                    <p id="mcp-install-method" className="text-body text-muted-foreground">安装方式</p>
                    <RadioGroup
                      aria-labelledby="mcp-install-method"
                      value={activeOption?.id ?? ""}
                      onValueChange={(id) => {
                        const opt = visiblePreviewOptions.find((o) => o.id === id);
                        if (opt && opt !== activeOption) onSelectPreview(opt);
                      }}
                      className={cn("-mx-3 w-auto", phase === "creating" && "pointer-events-none opacity-50")}
                      aria-disabled={phase === "creating" || undefined}
                    >
                      {visiblePreviewOptions.map((opt, i) => (
                        <RadioItem key={opt.id} index={i} value={opt.id} label={opt.label} />
                      ))}
                    </RadioGroup>
                    {activeOption?.summary ? (
                      <p className="font-mono text-caption text-muted-foreground">{safeConnectionText(activeOption.summary)}</p>
                    ) : null}
                  </div>
                ) : null}
                <McpInstallFlow
                  key={`${selectedId ?? config.id}:${targetScopeKey}`}
                  config={config}
                  hasPreviewPicker={hasPreviewPicker}
                  targetScope={targetScope}
                  spaces={spaces}
                  onPhaseChange={handlePhaseChange}
                  onCancel={() => handleOpenChange(false)}
                  onComplete={(result) => {
                    const dialogWasOpen = openRef.current;
                    setPhase("done");
                    onPhaseChange?.("done");
                    onComplete?.(result, { dialogWasOpen });
                    if (dialogWasOpen) onOpenChange(false);
                  }}
                />
              </div>
            )}
          </DialogContent>
        </Dialog>
      ) : null}
    </>
  );
}
