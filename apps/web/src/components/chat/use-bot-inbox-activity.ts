import { useEffect, useState } from "react";
import { apiUrl, getSession } from "@/lib/api";
import { labels, type Mood } from "./agent-character/state";

export function useBotInboxActivity(space: string) {
  const [activity, setActivity] = useState<Record<string,Mood> | null>(null);
  useEffect(() => {
    let disposed = false;
    let retry: ReturnType<typeof setTimeout>;
    let request: AbortController | undefined;
    async function connect() {
      const token = getSession();
      if (disposed || document.hidden || !token) return;
      const controller = new AbortController();
      request = controller;
      let delay = 0;
      try {
        const response = await fetch(apiUrl(`/api/zakurabot/bots/activity?spaceId=${encodeURIComponent(space)}`), {headers:{Authorization:`Bearer ${token}`}, signal:controller.signal, cache:"no-store"});
        if (!response.ok || !response.body) throw new Error("Activity stream unavailable");
        const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
        let buffer = "";
        while (!disposed && !controller.signal.aborted) {
          const {done,value} = await reader.read();
          if (done) break;
          buffer += value;
          const lines = buffer.split("\n");
          buffer = lines.pop() ?? "";
          for (const line of lines) {
            const entries = Object.entries(JSON.parse(line));
            if (!controller.signal.aborted) setActivity(Object.fromEntries(entries.filter((entry): entry is [string,Mood] => typeof entry[1] === "string" && Object.hasOwn(labels,entry[1]))));
          }
        }
        delay = 250;
      } catch { delay = 2000; if (!controller.signal.aborted) setActivity(null); }
      if (!disposed && !controller.signal.aborted) retry = setTimeout(connect,delay);
    }
    function reset() { clearTimeout(retry); request?.abort(); setActivity(null); void connect(); }
    void connect();
    document.addEventListener("visibilitychange",reset);
    window.addEventListener("zakura_session_changed",reset);
    return () => { disposed=true; clearTimeout(retry); request?.abort(); document.removeEventListener("visibilitychange",reset); window.removeEventListener("zakura_session_changed",reset); };
  },[space]);
  return activity;
}
