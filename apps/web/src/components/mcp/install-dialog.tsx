"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useEffect, useRef, useState } from "react";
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

  return (
    <Dialog open={dialogMounted} modal={showChrome} onOpenChange={handleOpenChange}>
      <DialogContent
        showOverlay={showChrome}
        inert={!showChrome}
        className={cn(
          "min-w-0 grid-cols-1 overflow-y-auto p-4 sm:max-w-lg sm:p-6 [overflow-wrap:anywhere]",
          !showChrome &&
            "pointer-events-none fixed left-[-9999px] top-0 opacity-0",
        )}
        // 隐藏态不显示关闭按钮，避免误触
        showCloseButton={showChrome}
      >
        {showChrome ? (
          <DialogHeader className="min-w-0 gap-1 pr-8">
            <DialogTitle className="text-xl leading-tight font-normal">{headerTitle}</DialogTitle>
            {headerDesc ? (
              <DialogDescription>{headerDesc}</DialogDescription>
            ) : null}
          </DialogHeader>
        ) : null}

        {loading || !config ? (
          showChrome ? (
            <PageLoading />
          ) : null
        ) : (
          <div className={cn("space-y-4", !showChrome && "sr-only")}>
            {showChrome && hasPreviewPicker && (phase === "idle" || phase === "error") ? (
              <fieldset className="min-w-0 space-y-1">
                <legend className="mb-1 font-medium">安装方式</legend>
                {visiblePreviewOptions.map((opt) => {
                  const active = config.storeMeta?.prefer === opt.prefer &&
                    (opt.prefer === "http"
                      ? config.storeMeta.remoteUrl === opt.remoteUrl
                      : config.storeMeta.packageIndex === opt.packageIndex);
                  return (
                    <label key={opt.id} className="flex cursor-pointer items-start gap-3 rounded-xl p-3 transition-colors hover:bg-hover has-checked:bg-selected has-focus-visible:ring-2 has-focus-visible:ring-ring">
                      <input type="radio" name="mcp-install-method" checked={active}
                        className="mt-0.5 size-4 shrink-0 accent-foreground" onChange={() => onSelectPreview(opt)} />
                      <span className="min-w-0">
                        {opt.label}
                        <span className="mt-1 block text-muted-foreground">{safeConnectionText(opt.summary)}</span>
                      </span>
                    </label>
                  );
                })}
              </fieldset>
            ) : null}
            <McpInstallFlow
              key={`${selectedId ?? config.id}:${targetScopeKey}`}
              config={config}
              hasPreviewPicker={hasPreviewPicker}
              targetScope={targetScope}
              spaces={spaces}
              onPhaseChange={handlePhaseChange}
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
  );
}
