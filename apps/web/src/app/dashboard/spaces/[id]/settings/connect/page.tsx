"use client";

import { Suspense, useCallback, useEffect, useState } from "react";
import { useRouter, useSearchParams } from "next/navigation";
import { AgentPlatformsPanel } from "@/components/agent-platforms-panel";
import { SettingsHeader } from "@/components/settings-shell";
import { SpaceAccessPanel } from "@/components/space-access-panel";
import { useSpaceSettings } from "@/components/space-settings-layout";
import { PageLoading } from "@/components/ui/progress-linear";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { fetchAgents } from "@/lib/agents";
import type { ConnectProtocol } from "@/lib/space-connect";
import { fetchSpace, type SpaceItem } from "@/lib/spaces";

type ConnectTopTab = "platforms" | "mcp" | "gateway";

function SpaceConnectPageContent() {
  const { spaceId } = useSpaceSettings();
  const router = useRouter();
  const searchParams = useSearchParams();
  const rawTab = searchParams.get("tab");

  const activeTab: ConnectTopTab =
    rawTab === "gateway"
      ? "gateway"
      : rawTab === "mcp" || rawTab === "access"
        ? "mcp"
        : "platforms";
  const initialProtocol: ConnectProtocol =
    activeTab === "gateway" ? "gateway" : "mcp";

  const [space, setSpace] = useState<SpaceItem | null>(null);
  const [members, setMembers] = useState<{
    spaceId: string;
    agents: Array<{ id: string; name: string }>;
  }>({ spaceId: "", agents: [] });
  const [membersError, setMembersError] = useState<{
    spaceId: string;
    message: string;
  } | null>(null);
  const [spaceError, setSpaceError] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;
    setSpace(null);
    setSpaceError(null);
    void fetchSpace(spaceId)
      .then((row) => {
        if (!cancelled) setSpace(row);
      })
      .catch((err) => {
        if (!cancelled) {
          setSpaceError(err instanceof Error ? err.message : String(err));
        }
      });
    return () => {
      cancelled = true;
    };
  }, [spaceId]);

  useEffect(() => {
    let current = true;
    void fetchAgents()
      .then((agents) => {
        if (!current) return;
        setMembers({
          spaceId,
          agents: agents
            .filter((agent) => agent.spaceId === spaceId)
            .map(({ id, name }) => ({ id, name })),
        });
        setMembersError(null);
      })
      .catch(() => {
        if (current) {
          setMembersError({
            spaceId,
            message: "未能加载空间成员，请刷新后重试。渠道设置仍可保存。",
          });
        }
      });
    return () => {
      current = false;
    };
  }, [spaceId]);

  const setUrlTab = useCallback(
    (tabValue: "platforms" | "mcp" | "gateway") => {
      const base = `/dashboard/spaces/${encodeURIComponent(spaceId)}/settings/connect`;
      router.replace(`${base}?tab=${tabValue}`, { scroll: false });
    },
    [router, spaceId],
  );

  if (spaceError) {
    return (
      <p className="text-sm text-muted-foreground">空间不存在或无权访问。</p>
    );
  }
  if (!space) return <PageLoading />;

  return (
    <div className="settings-page">
      <SettingsHeader title="接入" />

      <Tabs
        value={activeTab}
        onValueChange={(next) => {
          if (next === "platforms" || next === "mcp" || next === "gateway") {
            setUrlTab(next);
          }
        }}
      >
        <TabsList variant="line" className="w-full justify-start overflow-x-auto">
          <TabsTrigger value="platforms">消息平台</TabsTrigger>
          <TabsTrigger value="mcp">MCP</TabsTrigger>
          <TabsTrigger value="gateway">AI Gateway</TabsTrigger>
        </TabsList>

        <TabsContent value="platforms" className="mt-4 space-y-3">
          {membersError?.spaceId === spaceId ? (
            <p role="status" className="text-sm text-muted-foreground">
              {membersError.message}
            </p>
          ) : null}
          <AgentPlatformsPanel
            spaceId={spaceId}
            memberAgents={members.spaceId === spaceId ? members.agents : []}
          />
        </TabsContent>

        <TabsContent value={activeTab === "gateway" ? "gateway" : "mcp"} className="mt-4">
          <SpaceAccessPanel
            key={space.id}
            space={space}
            initialProtocol={initialProtocol}
            hideProtocolTabs
            onProtocolChange={(protocol) => setUrlTab(protocol)}
          />
        </TabsContent>
      </Tabs>
    </div>
  );
}

export default function SpaceConnectPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <SpaceConnectPageContent />
    </Suspense>
  );
}
