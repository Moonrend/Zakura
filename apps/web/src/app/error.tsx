"use client";

import { useEffect } from "react";
import { reportClientError } from "@/lib/otel";
import { Button } from "@/components/ui/button";

const CHUNK_RELOAD_COOLDOWN_MS = 15_000;

function isChunkLoadError(error: Error): boolean {
  if (error.name === "ChunkLoadError") return true;
  const msg = error.message || "";
  return /Loading (?:CSS )?chunk [\S]+ failed|Failed to fetch dynamically imported module|Importing a module script failed/i.test(
    msg,
  );
}

export default function AppError({
  error,
  reset,
}: {
  error: Error & { digest?: string };
  reset: () => void;
}) {
  const chunkError = isChunkLoadError(error);

  useEffect(() => {
    reportClientError("client.react", error, {
      kind: chunkError ? "chunk-load-error" : "next-error",
    });
    if (!chunkError || typeof window === "undefined") return;
    try {
      const key = `zakura:chunk-reload:${window.location.pathname}`;
      const last = Number(sessionStorage.getItem(key) || "0");
      if (!last || Date.now() - last > CHUNK_RELOAD_COOLDOWN_MS) {
        sessionStorage.setItem(key, String(Date.now()));
        window.location.reload();
      }
    } catch {
      window.location.reload();
    }
  }, [error, chunkError]);

  return (
    <div className="mx-auto flex min-h-svh max-w-md flex-col items-start justify-center gap-4 px-4">
      <h1 className="text-[28px] font-normal sm:text-[34px]">
        {chunkError ? "页面已更新" : "无法显示页面"}
      </h1>
      <p role="alert" className="wrap-anywhere text-sm text-muted-foreground">
        {chunkError
          ? "请刷新以加载新版本。"
          : error.message || "请稍后重试。"}
      </p>
      <Button
        className="h-10 rounded-[6px]"
        type="button"
        onClick={() => {
          if (chunkError && typeof window !== "undefined") {
            window.location.reload();
            return;
          }
          reset();
        }}
      >
        {chunkError ? "刷新页面" : "重试"}
      </Button>
    </div>
  );
}
