"use client";

import { Suspense, useCallback, useEffect } from "react";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { ComputerCatalog } from "@/components/computer-catalog";
import { ServerComputerControls } from "@/components/server-computer-controls";
import { SpaceDisksPanel } from "@/components/space-disks-panel";
import { PageLoading } from "@/components/ui/progress-linear";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

type ComputerTab = "workspace" | "computers" | "disks";

function parseComputerTab(raw: string | null): ComputerTab {
  if (raw === "computers" || raw === "disks") return raw;
  return "workspace";
}

function SpaceComputerPageContent() {
  const { id } = useParams<{ id: string }>();
  const router = useRouter();
  const searchParams = useSearchParams();
  const rawTab = searchParams.get("tab");
  const tab = parseComputerTab(rawTab);

  useEffect(() => {
    if (rawTab === "acp") {
      router.replace(
        `/dashboard/spaces/${encodeURIComponent(id)}/settings/plugins?category=acp`,
      );
    }
  }, [id, rawTab, router]);

  const handleTabChange = useCallback(
    (next: string | number | null) => {
      const value = parseComputerTab(typeof next === "string" ? next : null);
      const base = `/dashboard/spaces/${encodeURIComponent(id)}/settings/computer`;
      router.replace(value === "workspace" ? base : `${base}?tab=${value}`, {
        scroll: false,
      });
    },
    [id, router],
  );

  if (rawTab === "acp") {
    return <PageLoading />;
  }

  return (
    <div className="settings-page min-w-0 [overflow-wrap:anywhere] [&_button]:rounded-[6px] [&_input]:rounded-[6px]">
      <h1 className="text-[28px] font-normal leading-tight md:text-[34px]">工作区</h1>

      <Tabs value={tab} onValueChange={handleTabChange}>
        <TabsList variant="line" className="h-auto w-full flex-wrap justify-start">
          <TabsTrigger value="workspace">主工作区</TabsTrigger>
          <TabsTrigger value="computers">其他电脑</TabsTrigger>
          <TabsTrigger value="disks">数据盘</TabsTrigger>
        </TabsList>

        <TabsContent value="workspace" className="mt-4">
          <ServerComputerControls key={id} spaceId={id} />
        </TabsContent>

        <TabsContent value="computers" className="mt-4">
          <ComputerCatalog spaceId={id} />
        </TabsContent>

        <TabsContent value="disks" className="mt-4">
          <SpaceDisksPanel spaceId={id} />
        </TabsContent>
      </Tabs>
    </div>
  );
}

export default function SpaceComputerPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <SpaceComputerPageContent />
    </Suspense>
  );
}
