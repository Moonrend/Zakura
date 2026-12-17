"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";
import { PageLoading } from "@/components/ui/progress-linear";

export default function SpaceToolCallsRedirectPage() {
  const router = useRouter();

  useEffect(() => {
    router.replace("/dashboard/tool-calls");
  }, [router]);

  return <PageLoading />;
}
