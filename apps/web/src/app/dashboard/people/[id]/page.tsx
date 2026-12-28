"use client";

import { useEffect, useState } from "react";
import Link from "next/link";
import { useParams } from "next/navigation";
import { ArrowLeft, Copy } from "lucide-react";
import { toast } from "sonner";
import { api, ApiError } from "@/lib/api";
import { formatWhen } from "@/lib/device-from-ua";
import { useMe } from "@/components/me-context";
import { ROLE_LABELS, personName, type Person } from "@/lib/people";
import { UserAvatar } from "@/components/user-avatar";
import { SettingsSection, SettingsHeader } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { PageLoading } from "@/components/ui/progress-linear";

export default function PersonPage() {
  const params = useParams<{ id: string }>();
  const me = useMe();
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
      <div className="space-y-4">
        <Button size="sm" variant="ghost" className="-ml-2" nativeButton={false} render={<Link href="/dashboard/settings/team" />}>
          <ArrowLeft />
          返回团队
        </Button>
        {error ? (
          <div className="space-y-2">
            <p role="alert" className="text-sm text-destructive">{error}</p>
            <Button variant="outline" onClick={() => setAttempt((n) => n + 1)}>重新加载资料</Button>
          </div>
        ) : <p className="text-sm text-muted-foreground">找不到这个人，可能已经离开团队。</p>}
      </div>
    );
  }

  const mine = person.id === me.user?.id;
  const role = ROLE_LABELS[person.role as keyof typeof ROLE_LABELS] ?? person.role;

  return (
    <div className="space-y-6">
      <Button size="sm" variant="ghost" className="-ml-2" nativeButton={false} render={<Link href="/dashboard/settings/team" />}>
        <ArrowLeft />
        团队
      </Button>

      <div className="flex items-start gap-4">
        <UserAvatar
          userId={person.id}
          name={person.name}
          email={person.email}
          avatarRev={person.avatarRev}
          size="xl"
        />
        <div className="min-w-0 flex-1 space-y-3">
          <SettingsHeader title={personName(person)} description={person.title} />
          {person.bio ? <p className="max-w-prose text-sm leading-6 whitespace-pre-wrap">{person.bio}</p> : null}
          {mine ? (
            <Button size="sm" variant="outline" nativeButton={false} render={<Link href="/dashboard/settings/account" />}>
              编辑资料
            </Button>
          ) : null}
        </div>
      </div>

      <SettingsSection>
        <dl className="grid gap-5 text-sm sm:grid-cols-2">
          <div className="space-y-1">
            <dt className="text-xs text-muted-foreground">邮箱</dt>
            <dd className="flex items-center gap-2">
              <span className="min-w-0 wrap-anywhere">{person.email}</span>
              <Button
                size="icon-xs"
                variant="ghost"
                aria-label="复制邮箱"
                onClick={async () => {
                  await navigator.clipboard.writeText(person.email);
                  toast.success("已复制邮箱");
                }}
              >
                <Copy />
              </Button>
            </dd>
          </div>
          <div className="space-y-1">
            <dt className="text-xs text-muted-foreground">角色</dt>
            <dd>{role}</dd>
          </div>
          <div className="space-y-1">
            <dt className="text-xs text-muted-foreground">加入团队</dt>
            <dd>{formatWhen(person.joinedAt)}</dd>
          </div>
          <div className="space-y-1">
            <dt className="text-xs text-muted-foreground">最近登录</dt>
            <dd>{person.lastLoginAt ? formatWhen(person.lastLoginAt) : "尚未登录"}</dd>
          </div>
        </dl>
      </SettingsSection>
    </div>
  );
}
