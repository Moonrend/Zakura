"use client";

import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import { Plus } from "lucide-react";
import { api, setSession } from "@/lib/api";
import { EmptyState, ListGroup, ListRow, PageHeader, PageShell, SettingsLoadError } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";

const ROLE_LABELS: Record<string, string> = {
  owner: "所有者",
  admin: "管理员",
  member: "成员",
};

type TenantItem = {
  role: string;
  tenant: {
    id: string;
    slug: string;
    name: string;
    onboardingCompleted: boolean;
  };
};

function errMessage(err: unknown) {
  return err instanceof Error ? err.message : String(err);
}

export default function TeamsSettingsPage() {
  const router = useRouter();
  const [list, setList] = useState<TenantItem[]>([]);
  const [currentId, setCurrentId] = useState("");
  const [multiTenant, setMultiTenant] = useState(false);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const [open, setOpen] = useState(false);
  const [switching, setSwitching] = useState<string | null>(null);

  const load = useCallback(async () => {
    setLoading(true);
    setLoadError("");
    try {
      const [tenantsRes, platform] = await Promise.all([
        api<{
          currentTenantId: string;
          tenants: TenantItem[];
          multiTenant?: boolean;
        }>("/api/tenants"),
        api<{ multiTenant?: boolean }>("/api/platform"),
      ]);
      const enabled = !!(platform.multiTenant ?? tenantsRes.multiTenant);
      setMultiTenant(enabled);
      if (!enabled) {
        router.replace("/dashboard/settings/team");
        return;
      }
      setList(tenantsRes.tenants);
      setCurrentId(tenantsRes.currentTenantId);
    } catch (err) {
      setLoadError(errMessage(err));
    } finally {
      setLoading(false);
    }
  }, [router]);

  useEffect(() => {
    void load();
  }, [load]);

  async function switchTo(tenantId: string) {
    if (tenantId === currentId || switching) return;
    setSwitching(tenantId);
    try {
      const res = await api<{ session: string; tenant: { onboardingCompleted?: boolean } }>(
        "/api/auth/switch-tenant",
        { method: "POST", json: { tenantId } },
      );
      setSession(res.session);
      toast.success("已切换团队");
      router.push(
        res.tenant?.onboardingCompleted === false ? "/onboarding" : "/dashboard/spaces",
      );
      router.refresh();
    } catch (err) {
      toast.error(errMessage(err));
    } finally {
      setSwitching(null);
    }
  }

  if (loading) return <PageLoading />;
  if (!loadError && !multiTenant) return null;

  if (loadError) {
    return (
      <PageShell width="narrow">
        <PageHeader title="我的团队" />
        <SettingsLoadError label="团队" error={loadError} onRetry={() => void load()} />
      </PageShell>
    );
  }

  return (
    <PageShell width="narrow">
      <PageHeader
        title="我的团队"
        description="你加入的所有团队。切换后，侧栏和设置都换成那个团队的。"
        actions={
          <Button leadingIcon={Plus} onClick={() => setOpen(true)}>
            新建团队
          </Button>
        }
      />

      {list.length ? (
        <ListGroup aria-label="我的团队">
          {list.map((item) => {
            const current = item.tenant.id === currentId;
            return (
              <ListRow
                key={item.tenant.id}
                title={item.tenant.name}
                description={`${ROLE_LABELS[item.role] ?? item.role}${item.tenant.onboardingCompleted ? "" : "，未完成引导"}`}
                meta={current ? "当前团队" : undefined}
                actions={
                  current ? (
                    !item.tenant.onboardingCompleted ? (
                      <Button size="compact" variant="secondary" render={<Link href="/onboarding" />}>
                        继续引导
                      </Button>
                    ) : null
                  ) : (
                    <Button
                      size="compact"
                      variant="secondary"
                      loading={switching === item.tenant.id}
                      disabled={Boolean(switching) && switching !== item.tenant.id}
                      onClick={() => void switchTo(item.tenant.id)}
                    >
                      切换
                    </Button>
                  )
                }
              />
            );
          })}
        </ListGroup>
      ) : (
        <div className="rounded-xl border border-border bg-card">
          <EmptyState
            title="还没有团队"
            description="新建一个团队，邀请成员一起使用。"
            action={
              <Button variant="secondary" size="compact" leadingIcon={Plus} onClick={() => setOpen(true)}>
                新建团队
              </Button>
            }
          />
        </div>
      )}

      <CreateTeamDialog open={open} onOpenChange={setOpen} />
    </PageShell>
  );
}

function CreateTeamDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const router = useRouter();
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setName("");
      setBusy(false);
      setError(null);
    }
  }, [open]);

  async function submit() {
    if (!name.trim() || busy) return;
    setBusy(true);
    setError(null);
    try {
      const res = await api<{ session: string }>("/api/tenants", {
        method: "POST",
        json: { name: name.trim() },
      });
      setSession(res.session);
      toast.success("团队已创建");
      onOpenChange(false);
      router.push("/onboarding");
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
          onSubmit={(e) => {
            e.preventDefault();
            void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle>新建团队</DialogTitle>
            <DialogDescription>创建后切换到新团队，并进入初始设置。</DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel htmlFor="tenant-name">团队名称</FieldLabel>
            <Input id="tenant-name" autoFocus value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          {error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null}
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" loading={busy} disabled={!name.trim()}>
              新建团队
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
