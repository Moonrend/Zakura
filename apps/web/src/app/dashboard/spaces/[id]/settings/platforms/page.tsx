"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";
import { useSpaceSettings } from "@/components/space-settings-layout";
import { PageLoading } from "@/components/ui/progress-linear";

export default function SpacePlatformsRedirectPage() {
  const { spaceId } = useSpaceSettings();
  const router = useRouter();

  useEffect(() => {
    router.replace(
      `/dashboard/spaces/${encodeURIComponent(spaceId)}/settings/connect?tab=platforms`,
    );
  }, [router, spaceId]);

  return <PageLoading />;
}
