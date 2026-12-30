"use client";

import { Suspense, useEffect } from "react";
import { useParams, useRouter, useSearchParams } from "next/navigation";
import { ComputerCatalog } from "@/components/computer-catalog";
import { ServerComputerControls } from "@/components/server-computer-controls";
import { PageHeader, PageShell } from "@/components/settings-shell";
import { SpaceDisksPanel } from "@/components/space-disks-panel";
import { useScrollToSection } from "@/components/space-settings-section";
import { PageLoading } from "@/components/ui/progress-linear";

// Old `?tab=` links land on the matching section of this one page.
function sectionFor(tab: string | null, disk: string | null): string | null {
  if (tab === "computers" || tab === "disks") return tab;
  if (tab === "workspace" && disk) return "workspace";
  return null;
}

function SpaceComputerPageContent() {
  const { id } = useParams<{ id: string }>();
  const router = useRouter();
  const searchParams = useSearchParams();
  const rawTab = searchParams.get("tab");

  useEffect(() => {
    if (rawTab === "acp") {
      router.replace(`/dashboard/spaces/${encodeURIComponent(id)}/settings/agents`);
    }
  }, [id, rawTab, router]);

  useScrollToSection(rawTab === "acp" ? null : sectionFor(rawTab, searchParams.get("disk")));

  if (rawTab === "acp") {
    return <PageLoading />;
  }

  return (
    <PageShell width="narrow">
      <PageHeader
        title="工作区"
        description="Bot 运行命令和读写文件的电脑，以及保存文件的数据盘。"
      />
      <ServerComputerControls key={id} spaceId={id} />
      <ComputerCatalog spaceId={id} />
      <SpaceDisksPanel spaceId={id} />
    </PageShell>
  );
}

export default function SpaceComputerPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <SpaceComputerPageContent />
    </Suspense>
  );
}
