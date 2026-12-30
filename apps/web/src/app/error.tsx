"use client";

import { useEffect } from "react";
import { reportClientError } from "@/lib/otel";
import { BrandMark } from "@/components/brand-mark";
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

  // The AuthScreen column, drawn by hand: an error page should depend on as
  // little of the app as possible.
  return (
    <main className="min-h-svh bg-background text-foreground">
      <div className="mx-auto w-full max-w-[22.5rem] px-6 pt-16 pb-16 text-sm wrap-anywhere sm:px-0 sm:pt-[max(4rem,15vh)]">
        <BrandMark iconClassName="size-7" />
        <div className="mt-10 mb-7 grid gap-1.5">
          <h1 className="text-[22px] leading-[30px] font-medium text-balance">
            {chunkError ? "页面已更新" : "无法显示页面"}
          </h1>
          <p role="alert" className="leading-[22px] text-pretty text-muted-foreground">
            {chunkError ? "请刷新以加载新版本。" : error.message || "请稍后重试。"}
          </p>
        </div>
        <Button
          className="w-full"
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
    </main>
  );
}
