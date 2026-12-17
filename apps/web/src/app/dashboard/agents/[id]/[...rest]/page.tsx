"use client";

import { useEffect } from "react";
import { useParams, useRouter } from "next/navigation";
import { PageLoading } from "@/components/ui/progress-linear";
import { fetchAgent } from "@/lib/agents";

export default function AgentSubrouteRedirect() {
  const { id } = useParams<{ id: string; rest: string[] }>();
  const router = useRouter();

  useEffect(() => {
    if (!id) return;
    let cancelled = false;
    void fetchAgent(id)
      .then((agent) => {
        if (cancelled) return;
        router.replace(
          agent.spaceId
            ? `/dashboard/spaces/${encodeURIComponent(agent.spaceId)}?agent=${encodeURIComponent(id)}`
            : "/dashboard/spaces",
        );
      })
      .catch(() => {
        if (!cancelled) router.replace("/dashboard/spaces");
      });
    return () => {
      cancelled = true;
    };
  }, [id, router]);

  return <PageLoading />;
}
