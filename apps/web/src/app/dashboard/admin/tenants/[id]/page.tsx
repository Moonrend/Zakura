"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import Link from "next/link";
import { useParams, useRouter } from "next/navigation";
import { toast } from "sonner";
import { MoreHorizontal, Plus } from "lucide-react";
import { api } from "@/lib/api";
import {
  ROLE_LABEL,
  errorMessage,
  memberStatusLabel,
  runnerStatusLabel,
  suspendTenant,
  unsuspendTenant,
  type AdminTenantDetail,
} from "@/lib/admin";
import { formatAbsolute, formatRelative } from "@/lib/format";
import { useAutoSave } from "@/hooks/use-auto-save";
import {
  PageHeader,
  PageShell,
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
} from "@/components/settings-shell";
import { SuspendDialog } from "@/components/admin/suspend-dialog";
import { RenameTenantDialog } from "@/components/admin/rename-tenant-dialog";
import { openRowOnClick } from "@/components/admin/admin-table";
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
import { DropdownContent, DropdownLabel, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { MenuItem } from "@/components/ui/menu-item";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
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

const ROLES = ["owner", "admin", "member"] as const;
const BACK = { href: "/dashboard/admin/tenants", label: "团队" };

/** SaaS-only — stripped from OSS builds. */
export default function AdminTenantDetailPage() {
  const params = useParams<{ id: string }>();
  const router = useRouter();
  const tenantId = params.id;
  const { confirm } = useConfirmDialog();

  const [data, setData] = useState<AdminTenantDetail | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState<"unsuspend" | "delete" | null>(null);
  const [removingId, setRemovingId] = useState<string | null>(null);
  const [suspendOpen, setSuspendOpen] = useState(false);
  const [addOpen, setAddOpen] = useState(false);
  const [renameOpen, setRenameOpen] = useState(false);

  const load = useCallback(async () => {
    try {
      setData(
        await api<AdminTenantDetail>(`/api/admin/tenants/${tenantId}`, { cacheTtlMs: false }),
      );
    } catch (err) {
      toast.error(errorMessage(err));
      router.replace("/dashboard/admin/tenants");
    } finally {
      setLoading(false);
    }
  }, [tenantId, router]);

  useEffect(() => {
    void load();
  }, [load]);

  const loadRef = useRef(load);
  loadRef.current = load;
  // Patches are keyed by membership id; each value is that member's new role.
  const roles = useAutoSave<Record<string, string>>(async (patch) => {
    try {
      for (const [membershipId, role] of Object.entries(patch)) {
        await api(`/api/admin/tenants/${tenantId}/members/${membershipId}`, {
          method: "PATCH",
          json: { role },
        });
      }
    } finally {
      await loadRef.current();
    }
  });

  function changeRole(membershipId: string, role: string) {
    setData((d) => d && {
      ...d,
      members: d.members.map((m) => (m.membershipId === membershipId ? { ...m, role } : m)),
    });
    roles.saveNow({ [membershipId]: role });
  }

  async function removeMember(membershipId: string, email: string) {
    const ok = await confirm({
      title: `将 ${email} 移出团队？`,
      description: "该用户会立即失去对这个团队的访问权限，账号本身保留。",
      confirmLabel: "移出团队",
    });
    if (!ok) return;
    setRemovingId(membershipId);
    try {
      await api(`/api/admin/tenants/${tenantId}/members/${membershipId}`, {
        method: "DELETE",
      });
      await load();
    } catch (err) {
      toast.error(errorMessage(err));
    } finally {
      setRemovingId(null);
    }
  }

  async function handleUnsuspend() {
    setBusy("unsuspend");
    try {
      await unsuspendTenant(tenantId);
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
      title: `删除团队 ${data.tenant.name}？`,
      description: `该团队下 ${data.members.length} 名成员的所有 Agent、工作区与数据都会被永久删除，且不可撤销。若只是想临时停用，请改用封禁。`,
      confirmLabel: "删除团队",
    });
    if (!ok) return;
    setBusy("delete");
    try {
      await api(`/api/admin/tenants/${tenantId}`, { method: "DELETE" });
      toast.success("已删除团队");
      router.replace("/dashboard/admin/tenants");
    } catch (err) {
      toast.error(errorMessage(err));
      setBusy(null);
    }
  }

  if (loading || !data) {
    return (
      <PageShell width="narrow">
        <PageHeader title="团队" back={BACK} />
        <PageLoading rows={6} />
      </PageShell>
    );
  }

  const { tenant } = data;
  const ownerCount = data.members.filter((m) => m.role === "owner").length;
  // The last owner can't be demoted or removed: a team always keeps one.
  const isLastOwner = (m: AdminTenantDetail["members"][number]) => m.role === "owner" && ownerCount === 1;

  return (
    <PageShell width="narrow">
      <PageHeader
        back={BACK}
        title={tenant.name}
        actions={
          <Button variant="secondary" onClick={() => setRenameOpen(true)}>
            重命名
          </Button>
        }
      />

      <SettingsSection title="资料">
        <SettingsRow label="标识">
          <span className="font-mono text-body text-muted-foreground wrap-anywhere">{tenant.slug}</span>
        </SettingsRow>
        {tenant.isDefault ? (
          <SettingsRow label="默认团队">
            <span className="text-body text-muted-foreground">是</span>
          </SettingsRow>
        ) : null}
        <SettingsRow label="引导">
          <span className="text-body text-muted-foreground">
            {tenant.onboardingCompleted ? "已完成" : "未完成"}
          </span>
        </SettingsRow>
        <SettingsRow label="创建时间">
          <span className="text-body text-muted-foreground" title={formatAbsolute(tenant.createdAt)}>
            {formatRelative(tenant.createdAt)}
          </span>
        </SettingsRow>
        <SettingsRow
          label="状态"
          description={
            tenant.suspended
              ? `${formatAbsolute(tenant.suspendedAt)} 封禁。原因：${tenant.suspendedReason || "未填写"}${
                  tenant.suspendedBy ? `。操作人：${tenant.suspendedBy.email}` : ""
                }`
              : undefined
          }
        >
          {tenant.suspended ? (
            <span className="text-body text-destructive">已封禁</span>
          ) : (
            <span className="text-body text-muted-foreground">正常</span>
          )}
        </SettingsRow>
      </SettingsSection>

      <SettingsSection
        title="成员"
        description={
          ownerCount === 1 ? "团队至少需要一位所有者。要更换所有者，先把另一位成员设为所有者。" : undefined
        }
        plain
        action={
          <>
            <SettingsSaveIndicator status={roles.status} error={roles.error} />
            <Button variant="secondary" size="compact" leadingIcon={Plus} onClick={() => setAddOpen(true)}>
              添加成员
            </Button>
          </>
        }
      >
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>用户</TableHead>
              <TableHead className="w-36">角色</TableHead>
              <TableHead className="w-24">状态</TableHead>
              <TableHead className="w-28">加入时间</TableHead>
              <TableHead className="w-12">
                <span className="sr-only">操作</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {data.members.length ? (
              data.members.map((m, index) => (
                <TableRow
                  key={m.membershipId}
                  index={index}
                  className="cursor-pointer"
                  onClick={openRowOnClick(() => router.push(`/dashboard/admin/users/${m.user.id}`))}
                >
                  <TableCell className="max-w-64">
                    <Link
                      href={`/dashboard/admin/users/${m.user.id}`}
                      className="block truncate font-medium text-foreground outline-none focus-visible:underline"
                    >
                      {m.user.name || m.user.email}
                    </Link>
                    {m.user.name ? <div className="truncate text-caption">{m.user.email}</div> : null}
                  </TableCell>
                  <TableCell>
                    <Select
                      size="compact"
                      disabled={isLastOwner(m)}
                      value={m.role}
                      onValueChange={(value) => {
                        if (value !== m.role) changeRole(m.membershipId, value);
                      }}
                    >
                      <SelectTrigger aria-label={`${m.user.email} 的角色`} className="w-28 min-w-0" />
                      <SelectContent>
                        {ROLES.map((r, i) => (
                          <SelectItem key={r} index={i} value={r}>
                            {ROLE_LABEL[r]}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  </TableCell>
                  <TableCell>
                    {m.user.suspended ? (
                      <span className="text-destructive">已封禁</span>
                    ) : (
                      memberStatusLabel(m.status)
                    )}
                  </TableCell>
                  <TableCell title={formatAbsolute(m.joinedAt)}>{formatRelative(m.joinedAt)}</TableCell>
                  <TableCell className="text-right">
                    <DropdownMenu size="compact">
                      <DropdownTrigger
                        render={
                          <Button
                            variant="ghost"
                            size="icon-compact"
                            loading={removingId === m.membershipId}
                            aria-label={`${m.user.email} 的操作`}
                          >
                            <MoreHorizontal />
                          </Button>
                        }
                      />
                      <DropdownContent align="end">
                        <MenuItem
                          index={0}
                          label="移出团队"
                          destructive
                          disabled={isLastOwner(m)}
                          onSelect={() => void removeMember(m.membershipId, m.user.email)}
                        />
                        {isLastOwner(m) ? (
                          <DropdownLabel className="max-w-56">唯一的所有者不能移出团队。</DropdownLabel>
                        ) : null}
                      </DropdownContent>
                    </DropdownMenu>
                  </TableCell>
                </TableRow>
              ))
            ) : (
              <TableEmpty
                columns={5}
                rows={2}
                title="没有成员"
                action={
                  <Button variant="secondary" size="compact" onClick={() => setAddOpen(true)}>
                    添加成员
                  </Button>
                }
              />
            )}
          </TableBody>
        </Table>
      </SettingsSection>

      {data.runners.length ? (
        <SettingsSection title="Runner" plain>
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
        {tenant.suspended ? (
          <SettingsRow label="解除封禁" description="恢复所有成员对该团队的访问。">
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
            label="封禁团队"
            description={tenant.isDefault ? "默认团队不能封禁。" : "所有成员立即无法访问该团队，可随时解除。"}
          >
            <Button
              variant="destructive"
              size="compact"
              disabled={busy !== null || tenant.isDefault}
              onClick={() => setSuspendOpen(true)}
            >
              封禁团队
            </Button>
          </SettingsRow>
        )}
        <SettingsRow
          label="删除团队"
          description={tenant.isDefault ? "默认团队不能删除。" : "永久删除该团队的 Agent、工作区与数据。"}
        >
          <Button
            variant="destructive"
            size="compact"
            loading={busy === "delete"}
            disabled={tenant.isDefault || (busy !== null && busy !== "delete")}
            onClick={() => void handleDelete()}
          >
            删除团队
          </Button>
        </SettingsRow>
      </SettingsSection>

      <SuspendDialog
        open={suspendOpen}
        onOpenChange={setSuspendOpen}
        subject={tenant.name}
        scope="tenant"
        onConfirm={async (reason) => {
          await suspendTenant(tenantId, reason || undefined);
          await load();
        }}
      />

      <RenameTenantDialog
        tenant={tenant}
        open={renameOpen}
        onOpenChange={setRenameOpen}
        onSaved={() => void load()}
      />

      <AddMemberDialog
        open={addOpen}
        onOpenChange={setAddOpen}
        tenantId={tenantId}
        onAdded={() => void load()}
      />
    </PageShell>
  );
}

function AddMemberDialog({
  open,
  onOpenChange,
  tenantId,
  onAdded,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  tenantId: string;
  onAdded: () => void;
}) {
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<string>("member");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit() {
    if (!email.trim()) {
      setError("请填写用户邮箱");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await api(`/api/admin/tenants/${tenantId}/members`, {
        method: "POST",
        json: { email: email.trim(), role },
      });
      setEmail("");
      setRole("member");
      onOpenChange(false);
      onAdded();
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <DialogContent size="sm">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle className="pr-7">添加成员</DialogTitle>
            <DialogDescription>按注册邮箱把已有用户加入这个团队。</DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-4">
            <Field>
              <FieldLabel htmlFor="add-member-email">用户邮箱</FieldLabel>
              <Input
                id="add-member-email"
                type="email"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
                autoFocus
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="add-member-role">角色</FieldLabel>
              <Select value={role} onValueChange={setRole}>
                <SelectTrigger id="add-member-role" className="w-full" />
                <SelectContent>
                  {ROLES.map((r, i) => (
                    <SelectItem key={r} index={i} value={r}>
                      {ROLE_LABEL[r]}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </div>
          {error ? (
            <p role="alert" className="mt-4 text-caption text-destructive wrap-anywhere">
              {error}
            </p>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="secondary" disabled={busy} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" loading={busy}>
              添加成员
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
