"use client";

import { useMemo, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import { MoreHorizontal, Plus } from "lucide-react";
import { api } from "@/lib/api";
import { errorMessage, suspendTenant, unsuspendTenant, type AdminTenantRow } from "@/lib/admin";
import { formatAbsolute, formatRelative } from "@/lib/format";
import { usePagedList } from "@/hooks/use-paged-list";
import { PageHeader, PageShell, SettingsLoadError } from "@/components/settings-shell";
import { SuspendDialog } from "@/components/admin/suspend-dialog";
import { RenameTenantDialog } from "@/components/admin/rename-tenant-dialog";
import { AdvancedFields } from "@/components/admin/advanced-fields";
import {
  FilterSelect,
  TableLoadingRows,
  openRowOnClick,
  useBusyRows,
  useClampPage,
} from "@/components/admin/admin-table";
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

const ONBOARDING_OPTIONS = [
  { value: "all", label: "全部引导" },
  { value: "completed", label: "引导已完成" },
  { value: "pending", label: "引导未完成" },
];

/** SaaS-only — stripped from OSS builds. */
export default function AdminTenantsPage() {
  const router = useRouter();
  const { confirm } = useConfirmDialog();
  const [status, setStatus] = useState(() =>
    typeof window !== "undefined" && new URLSearchParams(window.location.search).get("status") === "suspended" ? "suspended" : "all",
  );
  const [onboarding, setOnboarding] = useState("all");
  const filters = useMemo(() => ({ status, onboarding }), [status, onboarding]);

  const list = usePagedList<AdminTenantRow>({
    path: "/api/admin/tenants",
    defaultSort: "createdAt",
    filters,
  });

  useClampPage(list);
  const busy = useBusyRows();
  const [suspendTarget, setSuspendTarget] = useState<AdminTenantRow | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [renameTarget, setRenameTarget] = useState<AdminTenantRow | null>(null);

  // Patch the row at once, then refetch: the change may move it out of the
  // current filter or sort order.
  const { patchItem, reload } = list;
  function patchRow(id: string, patch: Partial<AdminTenantRow>) {
    patchItem((t) => t.id === id, patch);
    reload();
  }

  function rowAction(tenant: AdminTenantRow, action: () => Promise<void>) {
    return busy.run(tenant.id, async () => {
      try {
        await action();
      } catch (err) {
        toast.error(errorMessage(err));
      }
    });
  }

  function handleUnsuspend(tenant: AdminTenantRow) {
    return rowAction(tenant, async () => {
      await unsuspendTenant(tenant.id);
      patchRow(tenant.id, { suspended: false, suspendedAt: null, suspendedReason: null });
    });
  }

  async function handleDelete(tenant: AdminTenantRow) {
    const ok = await confirm({
      title: `删除团队 ${tenant.name}？`,
      description: `该团队下 ${tenant.memberCount} 名成员的所有 Agent、工作区与数据都会被永久删除，且不可撤销。若只是想临时停用，请改用封禁。`,
      confirmLabel: "删除团队",
    });
    if (!ok) return;
    await rowAction(tenant, async () => {
      await api(`/api/admin/tenants/${tenant.id}`, { method: "DELETE" });
      toast.success("已删除团队");
      reload();
    });
  }

  const showSkeleton = list.loading && !list.items.length;

  return (
    <PageShell>
      <PageHeader
        title="团队"
        actions={
          <Button leadingIcon={Plus} onClick={() => setCreateOpen(true)}>
            新建团队
          </Button>
        }
      />

      <div className="flex min-w-0 flex-col gap-3">
        <ListToolbar>
          <SearchField
            size="compact"
            value={list.query}
            onValueChange={list.setQuery}
            placeholder="搜索名称或标识"
            aria-label="搜索团队"
            className="w-64 max-w-full"
          />
          <FilterSelect label="状态" value={status} onChange={setStatus} options={STATUS_OPTIONS} />
          <FilterSelect label="引导" value={onboarding} onChange={setOnboarding} options={ONBOARDING_OPTIONS} />
        </ListToolbar>

        {list.error ? (
          <SettingsLoadError label="团队列表" error={list.error} onRetry={list.reload} />
        ) : (
          <div className="min-w-0 overflow-x-auto">
            <Table>
              <TableHeader>
                <TableRow>
                  <SortableTableHead columnKey="name" state={list.sortState} onSortChange={list.setSortState}>
                    团队
                  </SortableTableHead>
                  <TableHead className="w-24">状态</TableHead>
                  <TableHead className="w-20 text-right">成员</TableHead>
                  <TableHead className="w-24">引导</TableHead>
                  <SortableTableHead
                    columnKey="createdAt"
                    state={list.sortState}
                    onSortChange={list.setSortState}
                    className="w-32"
                  >
                    创建时间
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
                    title={list.query.trim() || status !== "all" || onboarding !== "all" ? "没有符合条件的团队" : "没有团队"}
                  />
                ) : (
                  list.items.map((t, index) => (
                    <TableRow
                      key={t.id}
                      index={index}
                      className="cursor-pointer"
                      onClick={openRowOnClick(() => router.push(`/dashboard/admin/tenants/${t.id}`))}
                    >
                      <TableCell className="max-w-80">
                        <Link
                          href={`/dashboard/admin/tenants/${t.id}`}
                          className="block truncate font-medium text-foreground outline-none focus-visible:underline"
                        >
                          {t.name}
                          {t.isDefault ? <span className="ml-2 font-normal text-muted-foreground">默认</span> : null}
                        </Link>
                        <div className="truncate font-mono text-caption">{t.slug}</div>
                      </TableCell>
                      <TableCell>
                        {t.suspended ? (
                          <span className="text-destructive" title={t.suspendedReason ?? undefined}>
                            已封禁
                          </span>
                        ) : (
                          "正常"
                        )}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">{t.memberCount}</TableCell>
                      <TableCell>{t.onboardingCompleted ? "已完成" : "未完成"}</TableCell>
                      <TableCell title={formatAbsolute(t.createdAt)}>{formatRelative(t.createdAt)}</TableCell>
                      <TableCell className="text-right">
                        <TenantRowMenu
                          tenant={t}
                          busy={busy.isBusy(t.id)}
                          onRename={() => setRenameTarget(t)}
                          onSuspend={() => setSuspendTarget(t)}
                          onUnsuspend={() => void handleUnsuspend(t)}
                          onDelete={() => void handleDelete(t)}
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
        subject={suspendTarget?.name ?? ""}
        scope="tenant"
        onConfirm={async (reason) => {
          if (!suspendTarget) return;
          const res = await suspendTenant(suspendTarget.id, reason || undefined);
          patchRow(suspendTarget.id, {
            suspended: true,
            suspendedAt: res.tenant.suspendedAt,
            suspendedReason: res.tenant.suspendedReason,
          });
        }}
      />

      <CreateTenantDialog open={createOpen} onOpenChange={setCreateOpen} onCreated={() => list.reload()} />

      <RenameTenantDialog
        tenant={renameTarget}
        open={!!renameTarget}
        onOpenChange={(open) => !open && setRenameTarget(null)}
        onSaved={(name) => {
          if (renameTarget) patchRow(renameTarget.id, { name });
        }}
      />
    </PageShell>
  );
}

function TenantRowMenu({
  tenant,
  busy,
  onRename,
  onSuspend,
  onUnsuspend,
  onDelete,
}: {
  tenant: AdminTenantRow;
  busy: boolean;
  onRename: () => void;
  onSuspend: () => void;
  onUnsuspend: () => void;
  onDelete: () => void;
}) {
  return (
    <DropdownMenu size="compact">
      <DropdownTrigger
        render={
          <Button variant="ghost" size="icon-compact" loading={busy} aria-label={`${tenant.name} 的操作`}>
            <MoreHorizontal />
          </Button>
        }
      />
      <DropdownContent align="end">
        <MenuItem index={0} label="重命名" onSelect={onRename} />
        <DropdownSeparator />
        {tenant.suspended ? (
          <MenuItem index={1} label="解除封禁" onSelect={onUnsuspend} />
        ) : (
          <MenuItem index={1} label="封禁团队" destructive disabled={tenant.isDefault} onSelect={onSuspend} />
        )}
        <MenuItem index={2} label="删除团队" destructive disabled={tenant.isDefault} onSelect={onDelete} />
        {tenant.isDefault ? <DropdownLabel className="max-w-56">默认团队不能封禁或删除。</DropdownLabel> : null}
      </DropdownContent>
    </DropdownMenu>
  );
}

function CreateTenantDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: () => void;
}) {
  const [name, setName] = useState("");
  const [slug, setSlug] = useState("");
  const [ownerEmail, setOwnerEmail] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit() {
    if (!name.trim()) {
      setError("请填写团队名称");
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await api("/api/admin/tenants", {
        method: "POST",
        json: {
          name: name.trim(),
          slug: slug.trim() || undefined,
          ownerEmail: ownerEmail.trim() || undefined,
        },
      });
      setName("");
      setSlug("");
      setOwnerEmail("");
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
            <DialogTitle className="pr-7">新建团队</DialogTitle>
            <DialogDescription className="sr-only">创建新的平台团队并指定所有者</DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-4">
            <Field>
              <FieldLabel htmlFor="new-tenant-name">团队名称</FieldLabel>
              <Input id="new-tenant-name" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
            </Field>
            <Field>
              <FieldLabel htmlFor="new-tenant-owner">所有者邮箱</FieldLabel>
              <Input
                id="new-tenant-owner"
                type="email"
                value={ownerEmail}
                onChange={(e) => setOwnerEmail(e.target.value)}
              />
              <FieldDescription>留空则由你本人担任。</FieldDescription>
            </Field>
            <AdvancedFields>
              <Field>
                <FieldLabel htmlFor="new-tenant-slug">标识</FieldLabel>
                <Input
                  id="new-tenant-slug"
                  value={slug}
                  onChange={(e) => setSlug(e.target.value)}
                  className="font-mono"
                  spellCheck={false}
                />
                <FieldDescription>留空则从名称生成。</FieldDescription>
              </Field>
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
              新建团队
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
