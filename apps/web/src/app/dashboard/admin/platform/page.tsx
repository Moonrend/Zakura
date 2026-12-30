"use client";

import { PageHeader, PageShell } from "@/components/settings-shell";
import { PlatformHeadscalePanel } from "@/components/platform-headscale-panel";
import { PlatformTransactionalEmailPanel } from "@/components/platform-transactional-email-panel";
import { PlatformSkillTokenPanel } from "@/components/skills/platform-skill-token-panel";
import { PlatformConnectorProvisionPanel } from "@/components/connections/platform-connector-provision";

/** SaaS-only — stripped from OSS builds. */
export default function AdminPlatformPage() {
  return (
    <PageShell width="narrow">
      <PageHeader title="平台服务" />
      <PlatformHeadscalePanel />
      <PlatformTransactionalEmailPanel />
      <PlatformSkillTokenPanel />
      <PlatformConnectorProvisionPanel />
    </PageShell>
  );
}
