"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";
import { PageLoading } from "@/components/ui/progress-linear";
import { fetchAgents } from "@/lib/agents";

export default function AgentConnectionsRedirectPage() {
  const router = useRouter();

  useEffect(() => {
    let cancelled = false;
    void fetchAgents()
      .then((agents) => {
        if (cancelled) return;
        const first = agents.find((a) => a.spaceId) ?? agents[0];
        if (first?.spaceId) {
          router.replace(
            `/dashboard/spaces/${encodeURIComponent(first.spaceId)}/settings/connect?tab=platforms`,
          );
        } else {
          router.replace("/dashboard/spaces");
        }
      })
      .catch(() => {
        if (!cancelled) router.replace("/dashboard/spaces");
      });
    return () => {
      cancelled = true;
    };
  }, [router]);

  return <PageLoading />;
}
