"use client";

import { Suspense, useCallback } from "react";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { ComputerCatalog } from "@/components/computer-catalog";
import { ServerComputerControls } from "@/components/server-computer-controls";
import { SettingsHeader } from "@/components/settings-shell";
import { SpaceAcpPanel } from "@/components/space-acp-panel";
import { SpaceDisksPanel } from "@/components/space-disks-panel";
import { PageLoading } from "@/components/ui/progress-linear";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";

type ComputerTab = "workspace" | "computers" | "disks" | "acp";

function parseComputerTab(raw: string | null): ComputerTab {
  if (raw === "computers" || raw === "disks" || raw === "acp") return raw;
  return "workspace";
}

function SpaceComputerPageContent() {
  const { id } = useParams<{ id: string }>();
  const router = useRouter();
  const searchParams = useSearchParams();
  const tab = parseComputerTab(searchParams.get("tab"));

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

  return (
    <div className="settings-page">
      <SettingsHeader title="工作区" />

      <Tabs value={tab} onValueChange={handleTabChange}>
        <TabsList variant="line" className="w-full justify-start overflow-x-auto">
          <TabsTrigger value="workspace">主工作区</TabsTrigger>
          <TabsTrigger value="computers">其他电脑</TabsTrigger>
          <TabsTrigger value="disks">数据盘</TabsTrigger>
          <TabsTrigger value="acp">ACP 代理</TabsTrigger>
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

        <TabsContent value="acp" className="mt-4">
          <SpaceAcpPanel spaceId={id} />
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
