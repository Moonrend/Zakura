"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { useTheme } from "next-themes";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { cn } from "@/lib/utils";
import {
  McpAppBridge,
  fetchMcpAppResource,
  mcpAppDocument,
  type McpAppRef,
  type McpAppResource,
  type McpAppScope,
} from "@/lib/mcp-app";

/** Reserved before the app reports its size, so the card never jumps. */
const INITIAL_HEIGHT = 240;
const MIN_HEIGHT = 96;
const MAX_HEIGHT = 640;
/** Mount when the card comes this close to the viewport, unmount beyond it. */
const VISIBILITY_MARGIN = "600px 0px";

export type McpAppFrameProps = {
  scope: McpAppScope;
  appRef: McpAppRef;
  /** Complete tool arguments (`ui/notifications/tool-input`). */
  toolInput?: Record<string, unknown>;
  /** CallToolResult once the call finished (`ui/notifications/tool-result`). */
  toolResult?: unknown;
  cancelled?: boolean;
  /** A collapsed card unmounts its iframe. */
  collapsed?: boolean;
  className?: string;
};

type Loaded = { resource: McpAppResource; server: string };

function clampHeight(height: number) {
  return Math.round(Math.min(MAX_HEIGHT, Math.max(MIN_HEIGHT, height)));
}

/**
 * One sandboxed iframe for an MCP App tool card. Nothing is fetched or
 * mounted until the card is near the viewport; scrolling far away or
 * collapsing the card tears the iframe down and keeps its last height.
 */
export function McpAppFrame({ scope, appRef, toolInput, toolResult, cancelled, collapsed, className }: McpAppFrameProps) {
  const containerRef = useRef<HTMLDivElement | null>(null);
  const frameRef = useRef<HTMLIFrameElement | null>(null);
  const bridgeRef = useRef<McpAppBridge | null>(null);
  const [visible, setVisible] = useState(false);
  const [loaded, setLoaded] = useState<Loaded | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [height, setHeight] = useState(INITIAL_HEIGHT);
  const { resolvedTheme } = useTheme();
  const { confirm } = useConfirmDialog();
  const theme: "light" | "dark" = resolvedTheme === "dark" ? "dark" : "light";
  const active = visible && !collapsed;

  useEffect(() => {
    const node = containerRef.current;
    if (!node || typeof IntersectionObserver === "undefined") {
      setVisible(true);
      return;
    }
    const observer = new IntersectionObserver((entries) => {
      for (const entry of entries) setVisible(entry.isIntersecting);
    }, { rootMargin: VISIBILITY_MARGIN });
    observer.observe(node);
    return () => observer.disconnect();
  }, []);

  const refKey = `${scope.agentId}|${scope.sessionId}|${scope.runId}|${appRef.instanceId}|${appRef.tool}|${appRef.resourceUri}`;
  useEffect(() => {
    if (!active || loaded) return;
    const controller = new AbortController();
    setError(null);
    fetchMcpAppResource(scope, appRef, controller.signal)
      .then((res) => {
        if (!controller.signal.aborted) setLoaded({ resource: res.resource, server: res.server });
      })
      .catch((err: unknown) => {
        if (!controller.signal.aborted) setError(err instanceof Error ? err.message : String(err));
      });
    return () => controller.abort();
    // refKey covers scope and appRef.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active, loaded, refKey]);

  const srcDoc = useMemo(() => (loaded ? mcpAppDocument(loaded.resource) : ""), [loaded]);
  const latest = useRef({ toolInput, toolResult, cancelled, theme });
  latest.current = { toolInput, toolResult, cancelled, theme };

  useEffect(() => {
    const frame = frameRef.current;
    if (!active || !loaded || !frame) return;
    const bridge = new McpAppBridge(frame, {
      scope,
      ref: appRef,
      server: loaded.server,
      csp: loaded.resource.csp,
      ...latest.current,
      maxHeight: MAX_HEIGHT,
      onSizeChange: (next) => setHeight(clampHeight(next)),
      confirmOpenLink: (url) => confirm({ title: "打开外部链接？", description: `${loaded.server} 请求打开：${url}`, confirmLabel: "打开" }),
    });
    bridgeRef.current = bridge;
    return () => {
      bridge.dispose();
      bridgeRef.current = null;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [active, loaded, refKey]);

  useEffect(() => {
    bridgeRef.current?.update({ toolInput, toolResult, cancelled, theme });
  }, [toolInput, toolResult, cancelled, theme]);

  const bordered = loaded?.resource.prefersBorder !== false;
  return (
    <div className={cn("flex min-w-0 flex-col gap-1.5", className)}>
      <div
        ref={containerRef}
        className={cn("relative min-w-0 overflow-hidden rounded-xl transition-[height] duration-150 ease-out motion-reduce:transition-none", bordered && "border border-border bg-card")}
        style={{ height: collapsed ? 0 : height }}
      >
        {active && loaded ? (
          <iframe
            ref={frameRef}
            title={`${loaded.server} 应用`}
            srcDoc={srcDoc}
            sandbox="allow-scripts"
            referrerPolicy="no-referrer"
            className="block h-full w-full border-0 bg-transparent"
          />
        ) : !collapsed ? (
          <div className="flex h-full items-center justify-center px-3">
            {error ? (
              <p className="text-caption text-destructive wrap-anywhere" role="alert">无法加载应用：{error}</p>
            ) : (
              <p className="text-caption text-muted-foreground">{visible ? "正在加载应用…" : "应用"}</p>
            )}
          </div>
        ) : null}
      </div>
      {loaded && !collapsed ? (
        <p className="text-caption text-muted-foreground">由 {loaded.server} 提供，在隔离环境中运行</p>
      ) : null}
    </div>
  );
}
