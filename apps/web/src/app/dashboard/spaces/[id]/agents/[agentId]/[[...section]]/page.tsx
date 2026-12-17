"use client";

import { useEffect } from "react";
import { useParams, useRouter } from "next/navigation";
import { PageLoading } from "@/components/ui/progress-linear";

export default function SpaceAgentRedirectPage() {
  const { id, agentId } = useParams<{
    id: string;
    agentId: string;
    section?: string[];
  }>();
  const router = useRouter();

  useEffect(() => {
    if (!id || !agentId) return;
    router.replace(
      `/dashboard/spaces/${encodeURIComponent(id)}?agent=${encodeURIComponent(agentId)}`,
    );
  }, [id, agentId, router]);

  return <PageLoading />;
}
