"use client";

import { Suspense, useEffect, useState } from "react";
import { useSearchParams } from "next/navigation";
import { AgentPlatformsPanel } from "@/components/agent-platforms-panel";
import {
  PageHeader,
  PageShell,
  SettingsLoadError,
} from "@/components/settings-shell";
import { SpaceAccessPanel } from "@/components/space-access-panel";
import { useSpaceSettings } from "@/components/space-settings-layout";
import { useScrollToSection } from "@/components/space-settings-section";
import { PageLoading } from "@/components/ui/progress-linear";
import { fetchAgents } from "@/lib/agents";
import { fetchSpace, type SpaceItem } from "@/lib/spaces";

// Old `?tab=` links land on the matching section of this one page.
function sectionFor(tab: string | null): string | null {
  if (tab === "access" || tab === "mcp" || tab === "gateway") return tab;
  return null;
}

function SpaceConnectPageContent() {
  const { spaceId } = useSpaceSettings();
  const searchParams = useSearchParams();
  const [retry, setRetry] = useState(0);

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
  }, [spaceId, retry]);

  useScrollToSection(space ? sectionFor(searchParams.get("tab")) : null);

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

  return (
    <PageShell width="narrow">
      <PageHeader
        title="接入"
        description="让消息平台、MCP 客户端和 AI SDK 使用这个空间。"
      />
      {spaceError ? (
        <SettingsLoadError label="空间" error={spaceError} onRetry={() => setRetry((value) => value + 1)} />
      ) : !space ? (
        <PageLoading rows={4} />
      ) : (
        <>
          <div id="platforms" className="scroll-mt-20">
            <AgentPlatformsPanel
              spaceId={spaceId}
              memberAgents={members.spaceId === spaceId ? members.agents : []}
              title="消息平台"
              description="在 Telegram、Slack 等平台上和空间里的 Bot 对话。同一个平台可以添加多个机器人。"
              notice={membersError?.spaceId === spaceId ? (
                <p role="status" className="text-caption text-muted-foreground">
                  {membersError.message}
                </p>
              ) : undefined}
            />
          </div>
          <SpaceAccessPanel key={space.id} space={space} />
        </>
      )}
    </PageShell>
  );
}

export default function SpaceConnectPage() {
  return (
    <Suspense fallback={<PageLoading />}>
      <SpaceConnectPageContent />
    </Suspense>
  );
}
