"use client";

import { useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import { MoreHorizontal, Plus } from "lucide-react";
import { api } from "@/lib/api";
import {
  ROLE_LABEL,
  errorMessage,
  suspendUser,
  unsuspendUser,
  type AdminUserRow,
} from "@/lib/admin";
import { formatAbsolute, formatRelative } from "@/lib/format";
import { usePagedList } from "@/hooks/use-paged-list";
import { PageHeader, PageShell, SettingsLoadError, switchLabelHidden } from "@/components/settings-shell";
import { SuspendDialog } from "@/components/admin/suspend-dialog";
import { EditUserDialog } from "@/components/admin/edit-user-dialog";
import { AdvancedFields } from "@/components/admin/advanced-fields";
import {
  FilterSelect,
  TableLoadingRows,
  openRowOnClick,
  useBusyRows,
  useClampPage,
} from "@/components/admin/admin-table";
import { useMe } from "@/components/me-context";
import { DataTablePagination, ListToolbar, SortableTableHead } from "@/components/ui/data-table";
import { SearchField } from "@/components/ui/search-field";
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
import {
  DropdownContent,
  DropdownLabel,
  DropdownMenu,
  DropdownSeparator,
  DropdownTrigger,
} from "@/components/ui/dropdown";
import { MenuItem } from "@/components/ui/menu-item";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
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

const COL_COUNT = 6;

const STATUS_OPTIONS = [
  { value: "all", label: "全部状态" },
  { value: "active", label: "正常" },
  { value: "suspended", label: "已封禁" },
];

const ROLE_OPTIONS = [
  { value: "all", label: "全部身份" },
  { value: "admin", label: "平台管理员" },
  { value: "user", label: "普通用户" },
];

/** SaaS-only — stripped from OSS builds. */
export default function AdminUsersPage() {
  const router = useRouter();
  const { confirm } = useConfirmDialog();
  const myId = useMe().user?.id;

  // 从概览页的「已封禁」链接进入时预选筛选项。
  // 用惰性初始值读一次即可，避免 useSearchParams 强制要求 Suspense 边界。
  const [status, setStatus] = useState(() => {
    if (typeof window === "undefined") return "all";
    const param = new URLSearchParams(window.location.search).get("status");
    return STATUS_OPTIONS.some((o) => o.value === param) ? param! : "all";
  });
  const [role, setRole] = useState("all");
  const filters = useMemo(() => ({ status, role }), [status, role]);

  const list = usePagedList<AdminUserRow>({
    path: "/api/admin/users",
    defaultSort: "createdAt",
    filters,
  });

  useClampPage(list);
  const busy = useBusyRows();
  const [suspendTarget, setSuspendTarget] = useState<AdminUserRow | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [editTarget, setEditTarget] = useState<AdminUserRow | null>(null);

  // Patch the row at once, then refetch: the change may move it out of the
  // current filter or sort order.
  const { patchItem, reload } = list;
  function patchRow(id: string, patch: Partial<AdminUserRow>) {
    patchItem((u) => u.id === id, patch);
    reload();
  }

  function rowAction(user: AdminUserRow, action: () => Promise<void>) {
    return busy.run(user.id, async () => {
      try {
        await action();
      } catch (err) {
        toast.error(errorMessage(err));
      }
    });
  }

  function toggleAdmin(user: AdminUserRow) {
    return rowAction(user, async () => {
      const res = await api<{ user: AdminUserRow }>(`/api/admin/users/${user.id}`, {
        method: "PATCH",
        json: { isPlatformAdmin: !user.isPlatformAdmin },
      });
      patchRow(user.id, {
        isPlatformAdmin: res.user.isPlatformAdmin,
        canUseLocalRunner: res.user.canUseLocalRunner,
      });
    });
  }

  function handleUnsuspend(user: AdminUserRow) {
    return rowAction(user, async () => {
      await unsuspendUser(user.id);
      patchRow(user.id, { suspended: false, suspendedAt: null, suspendedReason: null });
    });
  }

  async function handleDelete(user: AdminUserRow) {
    const ok = await confirm({
      title: `删除用户 ${user.email}？`,
      description:
        "该用户及其数据将被永久删除；只有该用户一人的团队会被一并删除。此操作不可撤销。",
      confirmLabel: "删除用户",
    });
    if (!ok) return;
    await rowAction(user, async () => {
      const res = await api<{ deletedTenants: number }>(`/api/admin/users/${user.id}`, {
        method: "DELETE",
      });
      toast.success(
        res.deletedTenants ? `已删除用户，并清理 ${res.deletedTenants} 个空团队` : "已删除用户",
      );
      reload();
    });
  }

  function applyAgentDefaults(user: AdminUserRow) {
    return rowAction(user, async () => {
      const result = await api<{ updated: number }>(
        `/api/admin/users/${user.id}/agent-defaults/apply`,
        { method: "POST" },
      );
      toast.success(`已为 ${result.updated} 个 Agent 应用默认网页服务`);
    });
  }

  const showSkeleton = list.loading && !list.items.length;

  return (
    <PageShell>
      <PageHeader
        title="用户"
        actions={
          <Button leadingIcon={Plus} onClick={() => setCreateOpen(true)}>
            新建用户
          </Button>
        }
      />

      <div className="flex min-w-0 flex-col gap-3">
        <ListToolbar>
          <SearchField
            size="compact"
            value={list.query}
            onValueChange={list.setQuery}
            placeholder="搜索邮箱或姓名"
            aria-label="搜索用户"
            className="w-64 max-w-full"
          />
          <FilterSelect label="状态" value={status} onChange={setStatus} options={STATUS_OPTIONS} />
          <FilterSelect label="身份" value={role} onChange={setRole} options={ROLE_OPTIONS} />
        </ListToolbar>

        {list.error ? (
          <SettingsLoadError label="用户列表" error={list.error} onRetry={list.reload} />
        ) : (
          <div className="min-w-0 overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <SortableTableHead columnKey="email" state={list.sortState} onSortChange={list.setSortState}>
                    用户
                  </SortableTableHead>
                  <TableHead className="w-24">状态</TableHead>
                  <TableHead>团队</TableHead>
                  <TableHead className="w-28">身份</TableHead>
                  <SortableTableHead
                    columnKey="createdAt"
                    state={list.sortState}
                    onSortChange={list.setSortState}
                    className="w-32"
                  >
                    注册时间
                  </SortableTableHead>
                  <TableHead className="w-12">
                    <span className="sr-only">操作</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {showSkeleton ? (
                  <TableLoadingRows columns={COL_COUNT} />
                ) : !list.items.length ? (
                  <TableEmpty
                    columns={COL_COUNT}
                    title={list.query.trim() || status !== "all" || role !== "all" ? "没有符合条件的用户" : "没有用户"}
                  />
                ) : (
                  list.items.map((u, index) => (
                    <TableRow
                      key={u.id}
                      index={index}
                      className="cursor-pointer"
                      onClick={openRowOnClick(() => router.push(`/dashboard/admin/users/${u.id}`))}
                    >
                      <TableCell className="max-w-72">
                        <Link
                          href={`/dashboard/admin/users/${u.id}`}
                          className="block truncate font-medium text-foreground outline-none focus-visible:underline"
                        >
                          {u.name || u.email}
                        </Link>
                        {u.name ? <div className="truncate text-caption">{u.email}</div> : null}
                      </TableCell>
                      <TableCell>
                        {u.suspended ? (
                          <span className="text-destructive" title={u.suspendedReason ?? undefined}>
                            已封禁
                          </span>
                        ) : (
                          "正常"
                        )}
                      </TableCell>
                      <TableCell className="max-w-64">
                        <span className="line-clamp-2 wrap-anywhere">
                          {u.tenants.length
                            ? u.tenants.map((t) => `${t.name}（${ROLE_LABEL[t.role] ?? t.role}）`).join("、")
                            : "—"}
                        </span>
                      </TableCell>
                      <TableCell>{u.isPlatformAdmin ? "平台管理员" : "普通用户"}</TableCell>
                      <TableCell title={formatAbsolute(u.createdAt)}>{formatRelative(u.createdAt)}</TableCell>
                      <TableCell className="text-right">
                        <UserRowMenu
                          user={u}
                          busy={busy.isBusy(u.id)}
                          isSelf={u.id === myId}
                          onEdit={() => setEditTarget(u)}
                          onApplyDefaults={() => void applyAgentDefaults(u)}
                          onToggleAdmin={() => void toggleAdmin(u)}
                          onSuspend={() => setSuspendTarget(u)}
                          onUnsuspend={() => void handleUnsuspend(u)}
                          onDelete={() => void handleDelete(u)}
                        />
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>
        )}

        {!list.error && (list.total > list.pageSize || list.page > 1) ? (
          <DataTablePagination
            page={list.page}
            pageSize={list.pageSize}
            total={list.total}
            loading={list.loading}
            onPageChange={list.setPage}
            onPageSizeChange={list.setPageSize}
          />
        ) : null}
      </div>

      <SuspendDialog
        open={!!suspendTarget}
        onOpenChange={(open) => !open && setSuspendTarget(null)}
        subject={suspendTarget?.email ?? ""}
        scope="user"
        onConfirm={async (reason) => {
          if (!suspendTarget) return;
          const res = await suspendUser(suspendTarget.id, reason || undefined);
          patchRow(suspendTarget.id, {
            suspended: true,
            suspendedAt: res.user.suspendedAt,
            suspendedReason: res.user.suspendedReason,
          });
        }}
      />

      <CreateUserDialog open={createOpen} onOpenChange={setCreateOpen} onCreated={() => list.reload()} />

      <EditUserDialog
        user={editTarget}
        open={!!editTarget}
        onOpenChange={(open) => !open && setEditTarget(null)}
        onSaved={(saved) => {
          if (editTarget && saved) patchRow(editTarget.id, saved);
        }}
      />
    </PageShell>
  );
}

function UserRowMenu({
  user,
  busy,
  isSelf,
  onEdit,
  onApplyDefaults,
  onToggleAdmin,
  onSuspend,
  onUnsuspend,
  onDelete,
}: {
  user: AdminUserRow;
  busy: boolean;
  /** The signed-in admin's own row: no locking themselves out. */
  isSelf: boolean;
  onEdit: () => void;
  onApplyDefaults: () => void;
  onToggleAdmin: () => void;
  onSuspend: () => void;
  onUnsuspend: () => void;
  onDelete: () => void;
}) {
  return (
    <DropdownMenu size="compact">
      <DropdownTrigger
        render={
          <Button
            variant="ghost"
            size="icon-compact"
            loading={busy}
            aria-label={`${user.email} 的操作`}
          >
            <MoreHorizontal />
          </Button>
        }
      />
      <DropdownContent align="end">
        <MenuItem index={0} label="编辑资料" onSelect={onEdit} />
        <MenuItem index={1} label="应用默认网页服务" onSelect={onApplyDefaults} />
        <MenuItem
          index={2}
          label={user.isPlatformAdmin ? "取消平台管理员" : "设为平台管理员"}
          disabled={user.suspended || (isSelf && user.isPlatformAdmin)}
          onSelect={onToggleAdmin}
        />
        <DropdownSeparator />
        {user.suspended ? (
          <MenuItem index={3} label="解除封禁" onSelect={onUnsuspend} />
        ) : (
          <MenuItem index={3} label="封禁用户" destructive disabled={isSelf} onSelect={onSuspend} />
        )}
        <MenuItem index={4} label="删除用户" destructive disabled={isSelf} onSelect={onDelete} />
        {isSelf ? (
          <DropdownLabel className="max-w-56">这是你自己的账号，不能封禁、删除或取消平台管理员。</DropdownLabel>
        ) : null}
      </DropdownContent>
    </DropdownMenu>
  );
}

function CreateUserDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: () => void;
}) {
  const [form, setForm] = useState({
    email: "",
    password: "",
    name: "",
    tenantName: "",
    isPlatformAdmin: false,
  });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  function reset() {
    setForm({ email: "", password: "", name: "", tenantName: "", isPlatformAdmin: false });
    setError(null);
  }

  async function submit() {
    if (!form.email.trim()) {
      setError("请填写邮箱");
      return;
    }
    if (form.password.length < 8) {
      setError("初始密码至少 8 位");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await api("/api/admin/users", {
        method: "POST",
        json: {
          email: form.email.trim(),
          password: form.password,
          name: form.name.trim() || undefined,
          tenantName: form.tenantName.trim() || undefined,
          isPlatformAdmin: form.isPlatformAdmin,
        },
      });
      reset();
      onOpenChange(false);
      onCreated();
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
            <DialogTitle className="pr-7">新建用户</DialogTitle>
            <DialogDescription>用邮箱和初始密码创建账号，并为其建立一个团队。</DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-4">
            <Field>
              <FieldLabel htmlFor="new-user-email">邮箱</FieldLabel>
              <Input
                id="new-user-email"
                type="email"
                value={form.email}
                onChange={(e) => setForm((f) => ({ ...f, email: e.target.value }))}
                autoComplete="off"
                autoFocus
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="new-user-password">初始密码</FieldLabel>
              <Input
                id="new-user-password"
                type="password"
                value={form.password}
                onChange={(e) => setForm((f) => ({ ...f, password: e.target.value }))}
                autoComplete="new-password"
              />
              <FieldDescription>至少 8 位。</FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="new-user-name">姓名</FieldLabel>
              <Input
                id="new-user-name"
                value={form.name}
                onChange={(e) => setForm((f) => ({ ...f, name: e.target.value }))}
              />
              <FieldDescription>可选。</FieldDescription>
            </Field>
            <AdvancedFields>
              <Field>
                <FieldLabel htmlFor="new-user-tenant">初始团队名</FieldLabel>
                <Input
                  id="new-user-tenant"
                  value={form.tenantName}
                  onChange={(e) => setForm((f) => ({ ...f, tenantName: e.target.value }))}
                />
                <FieldDescription>留空则用邮箱前缀生成。</FieldDescription>
              </Field>
              <div className="flex items-center justify-between gap-4">
                <span className="text-body font-medium">设为平台管理员</span>
                <Switch
                  label="设为平台管理员"
                  className={switchLabelHidden}
                  checked={form.isPlatformAdmin}
                  onToggle={() => setForm((f) => ({ ...f, isPlatformAdmin: !f.isPlatformAdmin }))}
                />
              </div>
            </AdvancedFields>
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
              新建用户
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
