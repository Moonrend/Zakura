"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { toast } from "sonner";
import { api } from "@/lib/api";
import {
  ROLE_LABEL,
  errorMessage,
  memberStatusLabel,
  runnerStatusLabel,
  suspendUser,
  unsuspendUser,
  type AdminUserDetail,
} from "@/lib/admin";
import { formatAbsolute, formatRelative } from "@/lib/format";
import { useAutoSave } from "@/hooks/use-auto-save";
import {
  PageHeader,
  PageShell,
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
  switchLabelHidden,
} from "@/components/settings-shell";
import { SuspendDialog } from "@/components/admin/suspend-dialog";
import { EditUserDialog } from "@/components/admin/edit-user-dialog";
import { openRowOnClick } from "@/components/admin/admin-table";
import { useMe } from "@/components/me-context";
import { UserUsagePanel } from "@/components/usage/user-usage-panel";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { PageLoading } from "@/components/ui/progress-linear";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableEmpty,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";

const BACK = { href: "/dashboard/admin/users", label: "用户" };

/** SaaS-only — stripped from OSS builds. */
export default function AdminUserDetailPage() {
  const params = useParams<{ id: string }>();
  const router = useRouter();
  const userId = params.id;
  const { confirm } = useConfirmDialog();
  const isSelf = useMe().user?.id === userId;

  const [data, setData] = useState<AdminUserDetail | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState<"defaults" | "unsuspend" | "delete" | null>(null);
  const [suspendOpen, setSuspendOpen] = useState(false);
  const [editOpen, setEditOpen] = useState(false);

  const load = useCallback(async () => {
    try {
      setData(await api<AdminUserDetail>(`/api/admin/users/${userId}`, { cacheTtlMs: false }));
    } catch (err) {
      toast.error(errorMessage(err));
      router.replace("/dashboard/admin/users");
    } finally {
      setLoading(false);
    }
  }, [userId, router]);

  useEffect(() => {
    void load();
  }, [load]);

  const loadRef = useRef(load);
  loadRef.current = load;
  const permissions = useAutoSave<{ isPlatformAdmin: boolean }>(async (patch) => {
    try {
      await api(`/api/admin/users/${userId}`, { method: "PATCH", json: patch });
    } finally {
      // Confirmed state on success, the old value back on failure.
      await loadRef.current();
    }
  });

  async function applyAgentDefaults() {
    setBusy("defaults");
    try {
      await api(`/api/admin/users/${userId}/agent-defaults/apply`, { method: "POST" });
      toast.success("已应用默认网页服务");
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setBusy(null);
    }
  }

  async function handleUnsuspend() {
    setBusy("unsuspend");
    try {
      await unsuspendUser(userId);
      await load();
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setBusy(null);
    }
  }

  async function handleDelete() {
    if (!data) return;
    const ok = await confirm({
      title: `删除用户 ${data.user.email}？`,
      description:
        "该用户及其数据将被永久删除；只有该用户一人的团队会被一并删除。此操作不可撤销。",
      confirmLabel: "删除用户",
    });
    if (!ok) return;
    setBusy("delete");
    try {
      const res = await api<{ deletedTenants: number }>(`/api/admin/users/${userId}`, { method: "DELETE" });
      toast.success(
        res.deletedTenants ? `已删除用户，并清理 ${res.deletedTenants} 个空团队` : "已删除用户",
      );
      router.replace("/dashboard/admin/users");
    } catch (err) {
      toast.error(errorMessage(err));
      setBusy(null);
    }
  }

  if (loading || !data) {
    return (
      <PageShell width="narrow">
        <PageHeader title="用户" back={BACK} />
        <PageLoading rows={6} />
      </PageShell>
    );
  }

  const { user } = data;
  const signIn = [user.hasPassword ? "邮箱密码" : null, ...data.identities.map((i) => i.provider)]
    .filter(Boolean)
    .join("、");

  return (
    <PageShell width="narrow">
      <PageHeader
        back={BACK}
        title={user.name || user.email}
        description={user.name ? user.email : undefined}
        actions={
          <>
            <SettingsSaveIndicator status={permissions.status} error={permissions.error} />
            <Button variant="secondary" onClick={() => setEditOpen(true)}>
              编辑资料
            </Button>
          </>
        }
      />

      <SettingsSection title="资料">
        <SettingsRow label="登录方式">
          <span className="text-body text-muted-foreground">{signIn || "仅 OAuth"}</span>
        </SettingsRow>
        <SettingsRow label="注册时间">
          <span className="text-body text-muted-foreground" title={formatAbsolute(user.createdAt)}>
            {formatRelative(user.createdAt)}
          </span>
        </SettingsRow>
        <SettingsRow
          label="状态"
          description={
            user.suspended
              ? `${formatAbsolute(user.suspendedAt)} 封禁。原因：${user.suspendedReason || "未填写"}${
                  user.suspendedBy ? `。操作人：${user.suspendedBy.email}` : ""
                }`
              : undefined
          }
        >
          {user.suspended ? (
            <span className="text-body text-destructive">已封禁</span>
          ) : (
            <span className="text-body text-muted-foreground">正常</span>
          )}
        </SettingsRow>
      </SettingsSection>

      <SettingsSection title="权限">
        <SettingsRow
          label="平台管理员"
          description={
            user.suspended
              ? "解除封禁后才能修改。"
              : isSelf && user.isPlatformAdmin
                ? "不能取消你自己的平台管理员，否则会失去后台访问。"
                : "可以进入平台后台，管理所有用户和团队。"
          }
        >
          <Switch
            label="平台管理员"
            className={switchLabelHidden}
            checked={user.isPlatformAdmin}
            disabled={user.suspended || (isSelf && user.isPlatformAdmin) || permissions.status === "saving"}
            onToggle={() => {
              const next = !user.isPlatformAdmin;
              setData((d) => d && { ...d, user: { ...d.user, isPlatformAdmin: next } });
              permissions.saveNow({ isPlatformAdmin: next });
            }}
          />
        </SettingsRow>
        <SettingsRow label="默认网页服务" description="按平台默认配置，为该用户已有的 Agent 启用网页搜索与抓取。">
          <Button
            variant="secondary"
            size="compact"
            loading={busy === "defaults"}
            disabled={user.suspended || (busy !== null && busy !== "defaults")}
            onClick={() => void applyAgentDefaults()}
          >
            应用
          </Button>
        </SettingsRow>
      </SettingsSection>

      <SettingsSection title="所属团队" plain>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>团队</TableHead>
              <TableHead className="w-24">角色</TableHead>
              <TableHead className="w-24">成员状态</TableHead>
              <TableHead className="w-28">加入时间</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {data.memberships.length ? (
              data.memberships.map((m, index) => (
                <TableRow
                  key={m.membershipId}
                  index={index}
                  className="cursor-pointer"
                  onClick={openRowOnClick(() => router.push(`/dashboard/admin/tenants/${m.tenantId}`))}
                >
                  <TableCell>
                    <Link
                      href={`/dashboard/admin/tenants/${m.tenantId}`}
                      className="font-medium text-foreground outline-none focus-visible:underline"
                    >
                      {m.name}
                    </Link>
                    <div className="font-mono text-caption">{m.slug}</div>
                  </TableCell>
                  <TableCell>{ROLE_LABEL[m.role] ?? m.role}</TableCell>
                  <TableCell>
                    {m.tenantSuspended ? (
                      <span className="text-destructive">团队已封禁</span>
                    ) : (
                      memberStatusLabel(m.status)
                    )}
                  </TableCell>
                  <TableCell title={formatAbsolute(m.joinedAt)}>{formatRelative(m.joinedAt)}</TableCell>
                </TableRow>
              ))
            ) : (
              <TableEmpty columns={4} rows={2} title="没有加入任何团队" />
            )}
          </TableBody>
        </Table>
      </SettingsSection>

      <UserUsagePanel userId={userId} scope="all" />

      {data.runners.length ? (
        <SettingsSection title="创建的 Runner" plain>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>名称</TableHead>
                <TableHead className="w-28">状态</TableHead>
                <TableHead className="w-24">共享</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {data.runners.map((r, index) => (
                <TableRow key={r.id} index={index}>
                  <TableCell className="font-medium text-foreground">{r.name}</TableCell>
                  <TableCell>{runnerStatusLabel(r.status)}</TableCell>
                  <TableCell>{r.isShared ? "是" : "否"}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </SettingsSection>
      ) : null}

      <SettingsSection title="封禁与删除">
        {user.suspended ? (
          <SettingsRow label="解除封禁" description="恢复该用户的访问权限。">
            <Button
              variant="secondary"
              size="compact"
              loading={busy === "unsuspend"}
              disabled={busy !== null && busy !== "unsuspend"}
              onClick={() => void handleUnsuspend()}
            >
              解除封禁
            </Button>
          </SettingsRow>
        ) : (
          <SettingsRow
            label="封禁用户"
            description={isSelf ? "不能封禁你自己的账号。" : "立即停止该用户的访问，可随时解除。"}
          >
            <Button
              variant="destructive"
              size="compact"
              disabled={isSelf || busy !== null}
              onClick={() => setSuspendOpen(true)}
            >
              封禁用户
            </Button>
          </SettingsRow>
        )}
        <SettingsRow
          label="删除用户"
          description={
            isSelf ? "不能删除你自己的账号。" : "永久删除该用户及其数据，只有该用户一人的团队会一并删除。"
          }
        >
          <Button
            variant="destructive"
            size="compact"
            loading={busy === "delete"}
            disabled={isSelf || (busy !== null && busy !== "delete")}
            onClick={() => void handleDelete()}
          >
            删除用户
          </Button>
        </SettingsRow>
      </SettingsSection>

      <SuspendDialog
        open={suspendOpen}
        onOpenChange={setSuspendOpen}
        subject={user.email}
        scope="user"
        onConfirm={async (reason) => {
          await suspendUser(userId, reason || undefined);
          await load();
        }}
      />

      <EditUserDialog
        user={user}
        open={editOpen}
        onOpenChange={setEditOpen}
        onSaved={(saved) => {
          if (saved) void load();
        }}
      />
    </PageShell>
  );
}
