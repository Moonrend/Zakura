"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { MoreHorizontal, Plus } from "lucide-react";
import { toast } from "sonner";
import { api, setSession } from "@/lib/api";
import { formatWhen } from "@/lib/device-from-ua";
import { ROLE_LABELS, type Person } from "@/lib/people";
import { useFuzzySearch } from "@/hooks/use-fuzzy-search";
import { useMe } from "@/components/me-context";
import {
  PageHeader,
  PageShell,
  SettingsFooter,
  SettingsLoadError,
  SettingsRow,
  SettingsSection,
  tableGroupClass,
} from "@/components/settings-shell";
import { UserAvatar } from "@/components/user-avatar";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputCopy } from "@/components/ui/input-copy";
import { MenuItem } from "@/components/ui/menu-item";
import { PageLoading } from "@/components/ui/progress-linear";
import { SearchField } from "@/components/ui/search-field";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableEmpty,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

type TeamInfo = {
  id: string;
  slug: string;
  name: string;
  isDefault?: boolean;
  onboardingCompleted: boolean;
  role: "owner" | "admin" | "member";
};

type Member = {
  id: string;
  userId?: string;
  role: "owner" | "admin" | "member";
  status: string;
  user: { id: string; email: string; name: string | null };
};

type Invite = {
  id: string;
  email: string;
  role: "admin" | "member";
  expiresAt: string;
};

type RosterRow = {
  id: string;
  email: string;
  name: string | null;
  title?: string | null;
  avatarRev?: number;
  lastLoginAt?: string | null;
  role: string;
  memberId: string | null;
};

const tableBox =
  tableGroupClass;

function roleLabel(role: string) {
  return ROLE_LABELS[role as keyof typeof ROLE_LABELS] ?? role;
}

function errMessage(error: unknown) {
  return error instanceof Error ? error.message : String(error);
}

export default function TeamSettingsPage() {
  const me = useMe();
  const router = useRouter();
  const { confirm } = useConfirmDialog();
  const [team, setTeam] = useState<TeamInfo | null>(null);
  const [name, setName] = useState("");
  const [members, setMembers] = useState<Member[]>([]);
  const [people, setPeople] = useState<Person[]>([]);
  const [invites, setInvites] = useState<Invite[]>([]);
  const [teamCount, setTeamCount] = useState(1);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [saving, setSaving] = useState(false);
  const [inviteOpen, setInviteOpen] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [query, setQuery] = useState("");

  const canManage = team?.role === "owner" || team?.role === "admin";
  const canLoadMembers = canManage && (me.multiTenant || me.edition === "saas");
  const canDelete = team?.role === "owner" && !team.isDefault && teamCount > 1;

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError("");
    try {
      // Use me.role to decide upfront whether to fire admin-only calls in
      // parallel with the tenant/current fetch, avoiding a sequential waterfall.
      const needAdmin =
        (me.role === "owner" || me.role === "admin") &&
        (me.multiTenant || me.edition === "saas");

      const [current, peopleResult, memberResult, inviteResult, teamsResult] =
        await Promise.all([
          api<TeamInfo>("/api/tenant/current"),
          api<{ people: Person[] }>("/api/tenant/people").catch((error) => {
            if (!needAdmin) throw error;
            return null;
          }),
          needAdmin
            ? api<{ members: Member[] }>("/api/tenant/members")
            : null,
          needAdmin
            ? api<{ invites: Invite[] }>("/api/tenant/invites")
            : null,
          needAdmin
            ? api<{ tenants: unknown[] }>("/api/tenants")
            : null,
        ]);

      setTeam(current);
      setName(current.name);

      if (peopleResult) setPeople(peopleResult.people);
      if (memberResult) setMembers(memberResult.members);
      if (inviteResult) setInvites(inviteResult.invites);
      if (teamsResult) setTeamCount(teamsResult.tenants.length);
    } catch (error) {
      setLoadError(errMessage(error));
    } finally {
      setLoading(false);
    }
  }, [me.role, me.edition, me.multiTenant]);

  useEffect(() => {
    void load();
  }, [load]);

  const peopleById = new Map(people.map((person) => [person.id, person]));
  const roster: RosterRow[] = canLoadMembers
    ? members.map((member) => {
        const id = member.userId ?? member.user.id;
        return { ...peopleById.get(id), ...member.user, id, role: member.role, memberId: member.id };
      })
    : people.map((person) => ({ ...person, memberId: null }));
  const shown = useFuzzySearch(roster, query, { keys: ["name", "email", "title"] });

  async function saveTeam() {
    if (!name.trim()) return toast.error("团队名称不能为空");
    setSaving(true);
    try {
      const updated = await api<{ name: string }>("/api/tenant/current", {
        method: "PATCH",
        json: { name: name.trim() },
      });
      setName(updated.name);
      setTeam((value) => (value ? { ...value, name: updated.name } : value));
      toast.success("团队名称已保存");
      router.refresh();
    } catch (error) {
      toast.error(errMessage(error));
    } finally {
      setSaving(false);
    }
  }

  async function updateMemberRole(id: string, role: "member" | "admin") {
    try {
      await api(`/api/tenant/members/${id}`, { method: "PATCH", json: { role } });
      setMembers((items) => items.map((item) => (item.id === id ? { ...item, role } : item)));
    } catch (error) {
      toast.error(errMessage(error));
    }
  }

  async function removeMember(id: string, email: string) {
    if (!(await confirm({
      title: `将 ${email} 移出团队？`,
      description: "该成员将立即失去团队访问权限。",
      confirmLabel: "移出团队",
    }))) return;
    try {
      await api(`/api/tenant/members/${id}`, { method: "DELETE" });
      setMembers((items) => items.filter((item) => item.id !== id));
    } catch (error) {
      toast.error(errMessage(error));
    }
  }

  async function revokeInvite(invite: Invite) {
    try {
      await api(`/api/tenant/invites/${invite.id}`, { method: "DELETE" });
      setInvites((items) => items.filter((item) => item.id !== invite.id));
    } catch (error) {
      toast.error(errMessage(error));
    }
  }

  if (loading && !team) return <PageLoading />;
  if (!team) {
    return (
      <PageShell width="narrow">
        <PageHeader title="成员" />
        <SettingsLoadError label="团队" error={loadError || "无法加载团队"} onRetry={() => void load()} />
      </PageShell>
    );
  }

  const columns = canLoadMembers ? 4 : 3;

  return (
    <PageShell width="narrow">
      <PageHeader
        title="成员"
        description="团队的名称、成员和邀请。"
        actions={
          canLoadMembers ? (
            <Button leadingIcon={Plus} onClick={() => setInviteOpen(true)}>
              邀请成员
            </Button>
          ) : null
        }
      />

      <SettingsSection title="团队">
        {canManage ? (
          <SettingsRow label="团队名称" description="成员在侧栏和邀请邮件里看到的名字。" htmlFor="team-name">
            <Input
              id="team-name"
              className="w-60"
              value={name}
              onChange={(event) => setName(event.target.value)}
            />
          </SettingsRow>
        ) : (
          <SettingsRow label="团队名称" description={team.name} />
        )}
        <SettingsRow label="你的角色" description={roleLabel(team.role)} />
        {!team.onboardingCompleted ? (
          <SettingsRow label="团队引导" description="还有没完成的初始设置。">
            <Button size="compact" variant="secondary" render={<Link href="/onboarding" />}>
              继续引导
            </Button>
          </SettingsRow>
        ) : null}
        {canManage ? (
          <SettingsFooter>
            <Button
              loading={saving}
              disabled={!name.trim() || name.trim() === team.name}
              onClick={() => void saveTeam()}
            >
              保存
            </Button>
          </SettingsFooter>
        ) : null}
      </SettingsSection>

      <SettingsSection
        plain
        title="成员"
        description={`共 ${roster.length} 人。`}
        action={
          roster.length > 8 ? (
            <SearchField size="compact" className="w-56" placeholder="搜索成员" value={query} onValueChange={setQuery} />
          ) : null
        }
      >
        <div className={tableBox}>
          <Table size="compact">
            <TableHeader>
              <TableRow>
                <TableHead>成员</TableHead>
                <TableHead className="w-24">角色</TableHead>
                <TableHead className="w-40">最近登录</TableHead>
                {canLoadMembers ? <TableHead className="w-10"><span className="sr-only">操作</span></TableHead> : null}
              </TableRow>
            </TableHeader>
            <TableBody>
              {shown.map((row, index) => {
                const label = row.name || row.email;
                const manageable = Boolean(row.memberId) && row.role !== "owner";
                return (
                  <TableRow key={row.id} index={index}>
                    <TableCell>
                      <Link
                        href={`/dashboard/people/${encodeURIComponent(row.id)}`}
                        className="flex min-w-0 items-center gap-2.5 py-0.5"
                      >
                        <span aria-hidden className="shrink-0">
                          <UserAvatar userId={row.id} name={row.name} email={row.email} avatarRev={row.avatarRev} size="sm" />
                        </span>
                        <span className="min-w-0">
                          <span className="block truncate font-medium text-foreground">
                            {label}{row.id === me.user?.id ? "（我）" : ""}
                          </span>
                          {row.name ? <span className="block truncate text-caption">{row.email}</span> : null}
                        </span>
                      </Link>
                    </TableCell>
                    <TableCell>{roleLabel(row.role)}</TableCell>
                    <TableCell className="tabular-nums">{row.lastLoginAt ? formatWhen(row.lastLoginAt) : "—"}</TableCell>
                    {canLoadMembers ? (
                      <TableCell className="text-right">
                        {manageable && row.memberId ? (
                          <MemberMenu
                            label={label}
                            role={row.role}
                            onToggleAdmin={() =>
                              void updateMemberRole(row.memberId!, row.role === "admin" ? "member" : "admin")
                            }
                            onRemove={() => void removeMember(row.memberId!, row.email)}
                          />
                        ) : null}
                      </TableCell>
                    ) : null}
                  </TableRow>
                );
              })}
              {!shown.length ? (
                <TableEmpty
                  columns={columns}
                  rows={2}
                  title={query ? `没有匹配「${query}」的成员` : "还没有可显示的成员"}
                />
              ) : null}
            </TableBody>
          </Table>
        </div>
      </SettingsSection>

      {canLoadMembers && invites.length ? (
        <SettingsSection plain title="待接受的邀请">
          <div className={tableBox}>
            <Table size="compact">
              <TableHeader>
                <TableRow>
                  <TableHead>邮箱</TableHead>
                  <TableHead className="w-24">角色</TableHead>
                  <TableHead className="w-40">过期时间</TableHead>
                  <TableHead className="w-20"><span className="sr-only">操作</span></TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {invites.map((invite, index) => (
                  <TableRow key={invite.id} index={index}>
                    <TableCell className="text-foreground">{invite.email}</TableCell>
                    <TableCell>{roleLabel(invite.role)}</TableCell>
                    <TableCell className="tabular-nums">{formatWhen(invite.expiresAt)}</TableCell>
                    <TableCell className="text-right">
                      <Button
                        size="compact"
                        variant="ghost"
                        aria-label={`撤销 ${invite.email} 的邀请`}
                        onClick={() => void revokeInvite(invite)}
                      >
                        撤销
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        </SettingsSection>
      ) : null}

      {team.role === "owner" && me.multiTenant ? (
        <SettingsSection title="删除团队">
          <SettingsRow
            label="删除这个团队"
            description={
              team.isDefault
                ? "默认团队不能删除。"
                : teamCount <= 1
                  ? "至少要保留一个团队。"
                  : "团队里的 Space、模型、MCP 和所有配置都会永久删除，之后切换到你的其他团队。"
            }
          >
            <Button size="compact" variant="destructive" disabled={!canDelete} onClick={() => setDeleteOpen(true)}>
              删除团队
            </Button>
          </SettingsRow>
        </SettingsSection>
      ) : null}

      <InviteDialog
        open={inviteOpen}
        onOpenChange={setInviteOpen}
        teamName={team.name}
        onInvited={setInvites}
      />
      <DeleteTeamDialog open={deleteOpen} onOpenChange={setDeleteOpen} teamName={team.name} />
    </PageShell>
  );
}

function MemberMenu({
  label,
  role,
  onToggleAdmin,
  onRemove,
}: {
  label: string;
  role: string;
  onToggleAdmin: () => void;
  onRemove: () => void;
}) {
  return (
    <DropdownMenu size="compact">
      <DropdownTrigger
        render={
          <Button variant="ghost" size="icon-compact" aria-label={`${label} 的成员操作`}>
            <MoreHorizontal />
          </Button>
        }
      />
      <DropdownContent align="end">
        <MenuItem index={0} label={role === "admin" ? "设为普通成员" : "设为管理员"} onSelect={onToggleAdmin} />
        <MenuItem index={1} label="移出团队" destructive onSelect={onRemove} />
      </DropdownContent>
    </DropdownMenu>
  );
}

const INVITE_ROLES = [
  { value: "member", label: "成员" },
  { value: "admin", label: "管理员" },
] as const;

function InviteDialog({
  open,
  onOpenChange,
  teamName,
  onInvited,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  teamName: string;
  onInvited: (invites: Invite[]) => void;
}) {
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<"member" | "admin">("member");
  const [url, setUrl] = useState<string | null>(null);
  const [emailed, setEmailed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setEmail("");
      setRole("member");
      setUrl(null);
      setEmailed(false);
      setBusy(false);
      setError(null);
    }
  }, [open]);

  async function submit() {
    if (!email.trim() || busy) return;
    setBusy(true);
    setError(null);
    try {
      const result = await api<{ acceptUrl: string; emailed?: boolean }>("/api/tenant/invites", {
        method: "POST",
        json: { email: email.trim(), role },
      });
      setUrl(result.acceptUrl);
      setEmailed(Boolean(result.emailed));
      const { invites } = await api<{ invites: Invite[] }>("/api/tenant/invites", { cacheTtlMs: false });
      onInvited(invites);
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="sm">
        <form
          onSubmit={(event) => {
            event.preventDefault();
            if (url) onOpenChange(false);
            else void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle>邀请成员</DialogTitle>
            <DialogDescription>
              {url
                ? emailed
                  ? `邀请邮件已发送。也可以把链接直接发给对方，链接只显示这一次。`
                  : `复制链接发给对方，对方打开后即可加入。链接只显示这一次。`
                : `对方会收到加入${teamName}的邀请链接。`}
            </DialogDescription>
          </DialogHeader>
          {url ? (
            <InputCopy label="邀请链接" value={url} />
          ) : (
            <div className="flex flex-col gap-4">
              <Field>
                <FieldLabel htmlFor="invite-email">邮箱</FieldLabel>
                <Input
                  id="invite-email"
                  type="email"
                  autoFocus
                  autoComplete="off"
                  value={email}
                  onChange={(event) => setEmail(event.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="invite-role">角色</FieldLabel>
                <Select
                  value={role}
                  onValueChange={(value) => {
                    if (value === "member" || value === "admin") setRole(value);
                  }}
                >
                  <SelectTrigger id="invite-role" className="w-full" />
                  <SelectContent>
                    {INVITE_ROLES.map((item, index) => (
                      <SelectItem key={item.value} index={index} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
            </div>
          )}
          {error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null}
          <DialogFooter>
            {url ? (
              <Button type="submit">完成</Button>
            ) : (
              <>
                <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
                  取消
                </Button>
                <Button type="submit" loading={busy} disabled={!email.trim()}>
                  发送邀请
                </Button>
              </>
            )}
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function DeleteTeamDialog({
  open,
  onOpenChange,
  teamName,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  teamName: string;
}) {
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setTyped("");
      setBusy(false);
      setError(null);
    }
  }, [open]);

  async function submit() {
    if (typed !== teamName || busy) return;
    setBusy(true);
    setError(null);
    try {
      const result = await api<{
        session: string;
        team: { onboardingCompleted?: boolean };
      }>("/api/tenant/current", { method: "DELETE" });
      setSession(result.session);
      window.location.href =
        result.team.onboardingCompleted === false ? "/onboarding" : "/dashboard/spaces";
    } catch (err) {
      setError(errMessage(err));
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <DialogContent size="sm">
        <form
          onSubmit={(event) => {
            event.preventDefault();
            void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle className="pr-7 wrap-anywhere">永久删除“{teamName}”？</DialogTitle>
            <DialogDescription>
              团队内的 Space、模型、MCP、成员关系和所有配置都会永久删除，无法恢复。输入团队名称确认。
            </DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel htmlFor="delete-team-confirm">团队名称</FieldLabel>
            <Input
              id="delete-team-confirm"
              autoFocus
              autoComplete="off"
              value={typed}
              onChange={(event) => setTyped(event.target.value)}
            />
          </Field>
          {error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null}
          <DialogFooter>
            <Button type="button" variant="secondary" disabled={busy} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" variant="destructive" loading={busy} disabled={typed !== teamName}>
              删除团队
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
