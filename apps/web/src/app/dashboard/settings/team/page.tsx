"use client";

import { SettingsDialogContent } from "@/components/settings-dialog";
import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import {
  Copy,
  Loader2,
  MailPlus,
  MoreHorizontal,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { api, setSession } from "@/lib/api";
import { type Person } from "@/lib/people";
import { useMe } from "@/components/me-context";
import { SettingsHeader, SettingsSection } from "@/components/settings-shell";
import { UserAvatar } from "@/components/user-avatar";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { PageLoading } from "@/components/ui/progress-linear";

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

const roleLabels = { owner: "所有者", admin: "管理员", member: "成员" } as const;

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
  const [saving, setSaving] = useState(false);
  const [inviteOpen, setInviteOpen] = useState(false);
  const [inviteEmail, setInviteEmail] = useState("");
  const [inviteRole, setInviteRole] = useState<"member" | "admin">("member");
  const [inviteUrl, setInviteUrl] = useState<string | null>(null);
  const [inviteEmailed, setInviteEmailed] = useState(false);
  const [inviteBusy, setInviteBusy] = useState(false);
  const [deleteOpen, setDeleteOpen] = useState(false);
  const [deleteConfirm, setDeleteConfirm] = useState("");
  const [deleteBusy, setDeleteBusy] = useState(false);

  const canManage = team?.role === "owner" || team?.role === "admin";
  const canLoadMembers = canManage && (me.multiTenant || me.edition === "saas");
  const canDelete = team?.role === "owner" && !team.isDefault && teamCount > 1;

  const load = useCallback(async () => {
    setLoading(true);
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
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setLoading(false);
    }
  }, [me.role, me.edition, me.multiTenant]);

  useEffect(() => {
    void load();
  }, [load]);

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
      toast.success("团队信息已保存");
      router.refresh();
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setSaving(false);
    }
  }

  async function createInvite() {
    if (!inviteEmail.trim()) return toast.error("请填写邮箱");
    setInviteBusy(true);
    try {
      const result = await api<{ acceptUrl: string; emailed?: boolean }>("/api/tenant/invites", {
        method: "POST",
        json: { email: inviteEmail.trim(), role: inviteRole },
      });
      setInviteUrl(result.acceptUrl);
      setInviteEmailed(Boolean(result.emailed));
      setInviteEmail("");
      const { invites } = await api<{ invites: Invite[] }>("/api/tenant/invites", { cacheTtlMs: false });
      setInvites(invites);
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    } finally {
      setInviteBusy(false);
    }
  }

  async function updateMemberRole(id: string, role: "member" | "admin") {
    try {
      await api(`/api/tenant/members/${id}`, { method: "PATCH", json: { role } });
      setMembers((items) => items.map((item) => (item.id === id ? { ...item, role } : item)));
      toast.success("成员角色已更新");
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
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
      toast.success("成员已移除");
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    }
  }

  async function revokeInvite(id: string) {
    try {
      await api(`/api/tenant/invites/${id}`, { method: "DELETE" });
      setInvites((items) => items.filter((item) => item.id !== id));
      toast.success("邀请已撤销");
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
    }
  }

  async function deleteTeam() {
    if (!team || deleteConfirm !== team.name) return;
    setDeleteBusy(true);
    try {
      const result = await api<{
        session: string;
        team: { onboardingCompleted?: boolean };
      }>("/api/tenant/current", { method: "DELETE" });
      setSession(result.session);
      window.location.href =
        result.team.onboardingCompleted === false ? "/onboarding" : "/dashboard/spaces";
    } catch (error) {
      toast.error(error instanceof Error ? error.message : String(error));
      setDeleteBusy(false);
    }
  }

  const peopleById = new Map(people.map((person) => [person.id, person]));
  const roster = canLoadMembers
    ? members.map((member) => {
        const id = member.userId ?? member.user.id;
        return { ...peopleById.get(id), ...member.user, id, role: member.role, memberId: member.id };
      })
    : people.map((person) => ({ ...person, memberId: null }));

  if (loading) return <PageLoading />;
  if (!team) return <Button variant="outline" onClick={() => void load()}>重新加载团队</Button>;

  return (
    <div className="settings-page">
      <SettingsHeader
        title="团队"
        actions={
          <>
            {me.multiTenant ? (
              <Button size="sm" variant="outline" nativeButton={false} render={<Link href="/dashboard/settings/teams" />}>
                所有团队
              </Button>
            ) : null}
            {canLoadMembers ? (
              <Button size="sm" onClick={() => {
                setInviteUrl(null);
                setInviteEmailed(false);
                setInviteOpen(true);
              }}>
                <MailPlus />邀请成员
              </Button>
            ) : null}
          </>
        }
      />

      <SettingsSection>
        {canManage ? (
          <div className="flex flex-wrap items-end gap-3">
            <div className="min-w-0 flex-1 basis-44 space-y-2">
              <Label htmlFor="team-name">团队名称</Label>
              <Input id="team-name" value={name} onChange={(event) => setName(event.target.value)} />
            </div>
            <Button size="sm" variant="outline" disabled={saving || !name.trim() || name.trim() === team.name} onClick={() => void saveTeam()}>
              {saving ? <Loader2 className="animate-spin" /> : null}保存名称
            </Button>
          </div>
        ) : <p className="text-sm">{team.name} · {roleLabels[team.role]}</p>}
        {!team.onboardingCompleted ? <Link href="/onboarding" className="text-sm underline underline-offset-2">继续团队引导</Link> : null}
      </SettingsSection>

      <SettingsSection title={`成员（${roster.length}）`}>
        <ul className="space-y-1">
          {roster.map(({ id, name, email, avatarRev, title, role, memberId }) => (
            <li key={id} className="flex items-center gap-3 py-1 first:pt-0 last:pb-0">
              <Link className="group -mx-2 flex min-w-0 flex-1 items-center gap-3 rounded-lg p-2 transition-colors hover:bg-hover focus-visible:ring-2 focus-visible:ring-ring active:bg-selected" href={`/dashboard/people/${encodeURIComponent(id)}`}>
                <UserAvatar userId={id} name={name} email={email} avatarRev={avatarRev} />
                <div className="min-w-0">
                  <div className="text-sm font-medium group-hover:underline">
                    {name || email}{id === me.user?.id ? "（我）" : ""}
                  </div>
                  <div className="text-[13px] text-muted-foreground">{[title, name && email].filter(Boolean).join(" · ")}</div>
                </div>
              </Link>
              <span className="shrink-0 text-[13px] text-muted-foreground">{roleLabels[role as keyof typeof roleLabels] ?? role}</span>
              {memberId && role !== "owner" ? (
                <DropdownMenu>
                  <DropdownMenuTrigger render={<Button size="icon-sm" variant="ghost" aria-label={`${name || email} 的成员操作`} />}><MoreHorizontal /></DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuItem onClick={() => void updateMemberRole(memberId, role === "admin" ? "member" : "admin")}>
                      {role === "admin" ? "设为普通成员" : "设为管理员"}
                    </DropdownMenuItem>
                    <DropdownMenuItem variant="destructive" onClick={() => void removeMember(memberId, email)}>移出团队</DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              ) : canLoadMembers ? <span className="w-7" /> : null}
            </li>
          ))}
        </ul>
        {!roster.length ? <p className="text-sm text-muted-foreground">暂无可显示的成员</p> : null}
      </SettingsSection>

      {canLoadMembers && invites.length ? (
        <SettingsSection title="待接受邀请">
          <ul className="space-y-1">
            {invites.map((invite) => (
              <li key={invite.id} className="flex items-center gap-3 py-2 text-sm">
                <span className="min-w-0 flex-1">{invite.email}</span>
                <span className="text-[13px] text-muted-foreground">{roleLabels[invite.role]}</span>
                <Button size="sm" variant="ghost" aria-label={`撤销 ${invite.email} 的邀请`} onClick={() => void revokeInvite(invite.id)}>撤销</Button>
              </li>
            ))}
          </ul>
        </SettingsSection>
      ) : null}

      {team.role === "owner" && me.multiTenant ? (
        <SettingsSection>
          <div className="flex flex-wrap items-center justify-between gap-3">
            <p className="text-[13px] text-muted-foreground">
              {team.isDefault ? "默认团队不能删除。" : teamCount <= 1 ? "至少保留一个团队。" : "删除后无法恢复，将切换到其他团队。"}
            </p>
            <Button size="sm" variant="destructive" disabled={!canDelete} onClick={() => { setDeleteConfirm(""); setDeleteOpen(true); }}>
              <Trash2 />删除团队
            </Button>
          </div>
        </SettingsSection>
      ) : null}

      <Dialog open={inviteOpen} onOpenChange={setInviteOpen}>
        <SettingsDialogContent>
          <DialogHeader>
            <DialogTitle>邀请加入 {team.name}</DialogTitle>
            <DialogDescription className="sr-only">
              通过邮箱链接邀请新成员加入当前团队
            </DialogDescription>
          </DialogHeader>
          {inviteUrl ? (
            <div className="space-y-3">
              <p className="text-sm text-muted-foreground">
                {inviteEmailed
                  ? "邀请邮件已发送。链接仅显示一次。"
                  : "请复制链接并发给成员。链接仅显示一次。"}
              </p>
              <code className="block break-all rounded-[6px] border bg-muted/40 p-3 font-mono text-xs">{inviteUrl}</code>
              <Button variant="outline" onClick={async () => { await navigator.clipboard.writeText(inviteUrl); toast.success("邀请链接已复制"); }}><Copy className="size-3.5" />复制链接</Button>
            </div>
          ) : (
            <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_140px]">
              <div className="space-y-2">
                <Label htmlFor="invite-email">邮箱</Label>
                <Input id="invite-email" type="email" value={inviteEmail} onChange={(event) => setInviteEmail(event.target.value)} />
              </div>
              <div className="space-y-2">
                <Label htmlFor="invite-role">角色</Label>
                <Select
                  value={inviteRole}
                  onValueChange={(value) => { if (value === "member" || value === "admin") setInviteRole(value); }}
                  items={[{ value: "member", label: "成员" }, { value: "admin", label: "管理员" }]}
                >
                  <SelectTrigger id="invite-role" className="w-full"><SelectValue /></SelectTrigger>
                  <SelectContent>
                    <SelectItem value="member">成员</SelectItem>
                    <SelectItem value="admin">管理员</SelectItem>
                  </SelectContent>
                </Select>
              </div>
            </div>
          )}
          <DialogFooter>
            {inviteUrl ? <Button onClick={() => setInviteOpen(false)}>完成</Button> : (
              <Button disabled={inviteBusy || !inviteEmail.trim()} onClick={() => void createInvite()}>
                {inviteBusy ? <Loader2 className="animate-spin" /> : null}创建邀请
              </Button>
            )}
          </DialogFooter>
        </SettingsDialogContent>
      </Dialog>

      <Dialog open={deleteOpen} onOpenChange={setDeleteOpen}>
        <SettingsDialogContent>
          <DialogHeader>
            <DialogTitle>永久删除“{team.name}”？</DialogTitle>
            <DialogDescription>
              团队内的 Space、模型、MCP、成员关系和所有配置都会永久删除。请输入团队名称确认。
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="delete-team-confirm">团队名称</Label>
            <Input id="delete-team-confirm" value={deleteConfirm} onChange={(event) => setDeleteConfirm(event.target.value)} autoComplete="off" />
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDeleteOpen(false)}>取消</Button>
            <Button variant="destructive" disabled={deleteBusy || deleteConfirm !== team.name} onClick={() => void deleteTeam()}>
              {deleteBusy ? <Loader2 className="animate-spin" /> : <Trash2 />}永久删除团队
            </Button>
          </DialogFooter>
        </SettingsDialogContent>
      </Dialog>
    </div>
  );
}
