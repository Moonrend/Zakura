"use client";

import { SettingsDialogContent } from "@/components/settings-dialog";
import { useCallback, useEffect, useState } from "react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import { ArrowLeft, Loader2, Plus } from "lucide-react";
import { api, setSession } from "@/lib/api";
import { SettingsHeader, SettingsSection } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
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

export default function TeamsSettingsPage() {
  const router = useRouter();
  const [list, setList] = useState<TenantItem[]>([]);
  const [currentId, setCurrentId] = useState("");
  const [multiTenant, setMultiTenant] = useState(false);
  const [loading, setLoading] = useState(true);
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);

  const load = useCallback(async () => {
    setLoading(true);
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
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setLoading(false);
    }
  }, [router]);

  useEffect(() => {
    void load();
  }, [load]);

  async function switchTo(tenantId: string) {
    if (tenantId === currentId) return;
    setBusy(true);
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
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function createTenant() {
    if (!name.trim()) {
      toast.error("请填写名称");
      return;
    }
    setBusy(true);
    try {
      const res = await api<{ session: string }>("/api/tenants", {
        method: "POST",
        json: { name: name.trim() },
      });
      setSession(res.session);
      toast.success("团队已创建");
      setOpen(false);
      router.push("/onboarding");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  if (loading) {
    return <PageLoading />;
  }

  if (!multiTenant) return <Button variant="outline" onClick={() => void load()}>重新加载团队</Button>;

  return (
    <div className="settings-page">
      <div>
        <Button
          size="sm"
          variant="ghost"
          className="-ml-2 text-muted-foreground"
          nativeButton={false}
          render={<Link href="/dashboard/settings/team" />}
        >
          <ArrowLeft className="size-3.5" />
          返回团队
        </Button>
      </div>

      <SettingsHeader
        title="所有团队"
        actions={
          <Button size="sm" onClick={() => setOpen(true)}>
            <Plus className="size-3.5" />
            新建团队
          </Button>
        }
      />

      <SettingsSection>
        {!list.length ? <p className="text-sm text-muted-foreground">暂无团队</p> : null}
        <ul className="space-y-1">
          {list.map((item) => (
            <li
              key={item.tenant.id}
              className="flex items-center justify-between gap-3 py-3"
            >
              <div className="min-w-0">
                <div className="flex items-center gap-2">
                  <span className="wrap-anywhere text-sm font-medium">{item.tenant.name}</span>
                  {item.tenant.id === currentId ? (
                    <span className="shrink-0 text-xs text-muted-foreground">当前</span>
                  ) : null}
                </div>
                <div className="mt-1 text-xs text-muted-foreground">
                  {ROLE_LABELS[item.role] ?? item.role}
                  {!item.tenant.onboardingCompleted ? " · 未完成引导" : ""}
                </div>
              </div>
              <div className="flex gap-2">
                {item.tenant.id === currentId && !item.tenant.onboardingCompleted ? (
                  <Button
                    size="sm"
                    variant="outline"
                    nativeButton={false}
                    render={<Link href="/onboarding" />}
                  >
                    继续引导
                  </Button>
                ) : null}
                {item.tenant.id !== currentId ? (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={busy}
                    onClick={() => void switchTo(item.tenant.id)}
                  >
                    {item.tenant.onboardingCompleted ? "切换" : "切换并继续引导"}
                  </Button>
                ) : null}
              </div>
            </li>
          ))}
        </ul>
      </SettingsSection>

      <Dialog open={open} onOpenChange={setOpen}>
        <SettingsDialogContent>
          <DialogHeader>
            <DialogTitle>新建团队</DialogTitle>
            <DialogDescription className="sr-only">
              创建新团队并进入初始化引导
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-2">
            <Label htmlFor="tenant-name">团队名称</Label>
            <Input
              id="tenant-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setOpen(false)}>
              取消
            </Button>
            <Button disabled={busy} onClick={() => void createTenant()}>
              {busy ? <Loader2 className="animate-spin" /> : null}
              创建并进入引导
            </Button>
          </DialogFooter>
        </SettingsDialogContent>
      </Dialog>
    </div>
  );
}
