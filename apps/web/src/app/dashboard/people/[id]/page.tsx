"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { Copy } from "lucide-react";
import { toast } from "sonner";
import { api, ApiError } from "@/lib/api";
import { formatWhen } from "@/lib/device-from-ua";
import { useMe } from "@/components/me-context";
import { ROLE_LABELS, personName, type Person } from "@/lib/people";
import { UserAvatar } from "@/components/user-avatar";
import { PageHeader, PageShell, SettingsLoadError, SettingsRow, SettingsSection } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";
import { Tooltip } from "@/components/ui/tooltip";
import { MemberPermissionsSection } from "@/components/permissions/member-permissions";
import { usePermissions } from "@/hooks/use-permissions";

const back = { href: "/dashboard/settings/team", label: "成员" };

export default function PersonPage() {
  const params = useParams<{ id: string }>();
  const me = useMe();
  const { isTeamAdmin } = usePermissions();
  const [person, setPerson] = useState<Person | null | undefined>(undefined);

  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    setPerson(undefined);
    setError("");
    let alive = true;
    void api<{ person: Person }>(`/api/tenant/people/${encodeURIComponent(params.id)}`)
      .then((res) => {
        if (alive) setPerson(res.person);
      })
      .catch((err) => {
        if (!alive) return;
        if (err instanceof ApiError && err.status === 404) setPerson(null);
        else {
          setError(err instanceof Error ? err.message : String(err));
          setPerson(null);
        }
      });
    return () => {
      alive = false;
    };
  }, [params.id, attempt]);

  if (person === undefined) return <PageLoading />;

  if (!person) {
    return (
      <PageShell width="narrow">
        {error ? (
          <>
            <PageHeader back={back} title="成员" />
            <SettingsLoadError label="成员资料" error={error} onRetry={() => setAttempt((n) => n + 1)} />
          </>
        ) : (
          <PageHeader back={back} title="找不到这个成员" description="对方可能已经离开团队。" />
        )}
      </PageShell>
    );
  }

  const mine = person.id === me.user?.id;
  const role = ROLE_LABELS[person.role as keyof typeof ROLE_LABELS] ?? person.role;

  return (
    <PageShell width="narrow">
      <PageHeader
        back={back}
        title={
          <span className="flex min-w-0 items-center gap-3">
            <span aria-hidden className="shrink-0">
              <UserAvatar
                userId={person.id}
                name={person.name}
                email={person.email}
                avatarRev={person.avatarRev}
                size="lg"
              />
            </span>
            <span className="min-w-0 wrap-anywhere">{personName(person)}</span>
          </span>
        }
        description={person.title || undefined}
        actions={
          mine ? (
            <Button variant="secondary" render={<Link href="/dashboard/settings/account" />}>
              编辑资料
            </Button>
          ) : null
        }
      />

      <SettingsSection>
        <SettingsRow label="邮箱">
          <span className="min-w-0 text-body wrap-anywhere">{person.email}</span>
          <Tooltip content="复制邮箱">
            <Button
              size="icon-compact"
              variant="ghost"
              aria-label="复制邮箱"
              onClick={async () => {
                await navigator.clipboard.writeText(person.email);
                toast.success("已复制邮箱");
              }}
            >
              <Copy />
            </Button>
          </Tooltip>
        </SettingsRow>
        <SettingsRow label="角色">
          <span className="text-body">{role}</span>
        </SettingsRow>
        <SettingsRow label="加入团队">
          <span className="text-body tabular-nums">{formatWhen(person.joinedAt)}</span>
        </SettingsRow>
        <SettingsRow label="最近登录">
          <span className="text-body tabular-nums">{person.lastLoginAt ? formatWhen(person.lastLoginAt) : "尚未登录"}</span>
        </SettingsRow>
        {person.bio ? (
          <SettingsRow label="简介" stacked>
            <p className="max-w-prose text-body whitespace-pre-wrap">{person.bio}</p>
          </SettingsRow>
        ) : null}
      </SettingsSection>

      {isTeamAdmin ? <MemberPermissionsSection userId={person.id} /> : null}
    </PageShell>
  );
}
