"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import type { SaveStatus } from "@/hooks/use-auto-save";

/**
 * Status for settings that save the moment they change (switches, selects).
 * Pair with `SettingsSaveIndicator`: `const save = useSaveStatus(); save.run(() => api(…))`.
 */
export function useSaveStatus() {
  const [status, setStatus] = useState<SaveStatus>("idle");
  const [error, setError] = useState<string | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null);
  useEffect(() => () => {
    if (timer.current) clearTimeout(timer.current);
  }, []);
  const run = useCallback(async (job: () => Promise<void>) => {
    if (timer.current) clearTimeout(timer.current);
    setStatus("saving");
    setError(null);
    try {
      await job();
      setStatus("saved");
      timer.current = setTimeout(() => setStatus((s) => (s === "saved" ? "idle" : s)), 1600);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      setStatus("error");
    }
  }, []);
  return { status, error, run };
}
