"use client";

import { SpaceAcpPanel } from "@/components/space-acp-panel";
import { useSpaceSettings } from "@/components/space-settings-layout";

export default function SpaceAgentsPage() {
  const { spaceId } = useSpaceSettings();
  return <SpaceAcpPanel key={spaceId} spaceId={spaceId} />;
}
