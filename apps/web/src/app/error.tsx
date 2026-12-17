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
    <div className="mx-auto flex min-h-[40vh] max-w-lg flex-col items-start justify-center gap-3 px-6">
      <h1 className="font-heading text-xl font-semibold tracking-tight sm:text-2xl">
        {chunkError ? "前端资源已更新" : "页面出错了"}
      </h1>
      <p className="text-sm text-muted-foreground">
        {chunkError
          ? "检测到静态脚本分片已更新，请刷新页面加载最新版本。"
          : error.message || "未知错误"}
      </p>
      <Button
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
