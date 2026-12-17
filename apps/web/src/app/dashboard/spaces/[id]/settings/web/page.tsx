"use client";

import { useEffect } from "react";
import { useParams, useRouter } from "next/navigation";
import { PageLoading } from "@/components/ui/progress-linear";

export default function SpaceWebRedirectPage() {
  const { id } = useParams<{ id: string }>();
  const router = useRouter();

  useEffect(() => {
    if (!id) return;
    router.replace(`/dashboard/spaces/${encodeURIComponent(id)}/settings/mcp`);
  }, [id, router]);

  return <PageLoading />;
}
