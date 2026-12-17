"use client";

import { Suspense, useCallback } from "react";
import Link from "next/link";
import { ArrowLeft } from "lucide-react";
import { useRouter, useSearchParams } from "next/navigation";
import { SettingsHeader } from "@/components/settings-shell";
import { McpOfficialStorePanel } from "@/components/mcp/official-store-panel";
import { McpStorePanel } from "@/components/mcp/store-panel";
import { Button } from "@/components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { PageLoading } from "@/components/ui/progress-linear";

type StoreTab = "official" | "community";

function McpStorePageInner() {
  const router = useRouter();
  const searchParams = useSearchParams();
  const tab: StoreTab =
    searchParams.get("tab") === "community" ? "community" : "official";

  const setTab = useCallback(
    (next: string | number | null) => {
      const value = next === "community" ? "community" : "official";
      router.replace(
        value === "official"
          ? "/dashboard/mcp/store"
          : "/dashboard/mcp/store?tab=community",
      );
    },
    [router],
  );

  return (
    <div className="settings-page">
      <SettingsHeader
        title="MCP 商店"
        actions={
          <Button
            size="sm"
            variant="outline"
            nativeButton={false}
            render={<Link href="/dashboard/mcp" />}
          >
            <ArrowLeft className="size-3.5" />
            返回 MCP 服务
          </Button>
        }
      />
      <Tabs value={tab} onValueChange={setTab}>
        <TabsList variant="line" className="w-full justify-start sm:max-w-md">
          <TabsTrigger value="official">官方远程 MCP</TabsTrigger>
          <TabsTrigger value="community">社区 Registry</TabsTrigger>
        </TabsList>
        <TabsContent value="official" className="mt-5">
          <McpOfficialStorePanel />
        </TabsContent>
        <TabsContent value="community" className="mt-5">
          <McpStorePanel />
        </TabsContent>
      </Tabs>
    </div>
  );
}

export default function McpStorePage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <McpStorePageInner />
    </Suspense>
  );
}
