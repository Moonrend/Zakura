"use client";

import { SettingsDialogContent } from "@/components/settings-dialog";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import {
  ArrowUpCircle,
  Loader2,
  RefreshCw,
  ScrollText,
} from "lucide-react";
import { api } from "@/lib/api";
import { useMe } from "@/components/me-context";
import {
  subscribePlatformEvents,
  type PlatformServiceProgressSnapshot,
} from "@/lib/platform-events";
import { SettingsSection, SettingsHeader } from "@/components/settings-shell";
import { PlatformTransactionalEmailPanel } from "@/components/platform-transactional-email-panel";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { PageLoading, ProgressLinear } from "@/components/ui/progress-linear";

type LifecycleView = {
  state: string;
  label: string;
  detail: string;
  tone: "neutral" | "info" | "success" | "warn" | "danger";
  busy: boolean;
  actions: string[];
};

type PlatformService = {
  key: string;
  name: string;
  description: string;
  mapsTo: { kind: string; id: string };
  mode: "disabled" | "managed" | "external";
  status: string;
  healthStatus: string;
  endpointUrl: string | null;
  lastError: string | null;
  containers: Array<{ name: string; dockerId: string | null; role: string }>;
  config: {
    image?: string;
    hostPort?: number;
    hasApiKey: boolean;
  };
  catalogDefaultImage?: string;
  catalogDefaultHostPort?: number;
  lifecycle: LifecycleView;
  progress: PlatformServiceProgressSnapshot;
};

type ListPayload = {
  services: PlatformService[];
  canManage: boolean;
};

function progressLog(progress: PlatformServiceProgressSnapshot | undefined): string {
  if (!progress?.events?.length) return "";
  return progress.events.map((e) => e.message).join("\n");
}

export default function PlatformServicesPage() {
  const me = useMe();
  const router = useRouter();
  const { confirm } = useConfirmDialog();
  const [failed, setFailed] = useState(false);
  const [data, setData] = useState<ListPayload | null>(null);
  const [forbidden, setForbidden] = useState(false);
  const [actionKey, setActionKey] = useState<string | null>(null);
  const [configKey, setConfigKey] = useState<string | null>(null);
  const [logKey, setLogKey] = useState<string | null>(null);
  const [logRefreshing, setLogRefreshing] = useState(false);
  const [liveLogs, setLiveLogs] = useState<Record<string, string>>({});
  const [containerLogs, setContainerLogs] = useState<Record<string, string>>({});
  const [drafts, setDrafts] = useState<
    Record<string, { hostPort: string; image: string }>
  >({});
  const editing = useRef<string | null>(null);
  editing.current = configKey;
  const logPreRef = useRef<HTMLPreElement | null>(null);

  useEffect(() => {
    if (me.multiTenant && !me.isPlatformAdmin) {
      setForbidden(true);
      router.replace("/dashboard");
    }
  }, [me.multiTenant, me.isPlatformAdmin, router]);

  const load = useCallback(async () => {
    try {
      const res = await api<ListPayload>("/api/platform-services");
      setFailed(false);
      setData(res);
      setForbidden(false);
      setDrafts((prev) => {
        const next = { ...prev };
        for (const s of res.services) {
          if (s.key === editing.current && prev[s.key]) continue;
          next[s.key] = {
            hostPort:
              s.config.hostPort != null
                ? String(s.config.hostPort)
                : (prev[s.key]?.hostPort ?? ""),
            image: s.config.image ?? prev[s.key]?.image ?? "",
          };
        }
        return next;
      });
      setLiveLogs((prev) => {
        const next = { ...prev };
        for (const s of res.services) {
          const t = progressLog(s.progress);
          if (t) next[s.key] = t;
        }
        return next;
      });
    } catch (err) {
      const msg = err instanceof Error ? err.message : String(err);
      if (/403|Forbidden/i.test(msg)) {
        setForbidden(true);
        return;
      }
      setFailed(true);
      toast.error(msg);
    }
  }, []);

  useEffect(() => {
    if (me.multiTenant && !me.isPlatformAdmin) return;
    void load();
  }, [load, me.multiTenant, me.isPlatformAdmin]);

  useEffect(() => {
    if (me.multiTenant && !me.isPlatformAdmin) return;
    return subscribePlatformEvents(
      (ev) => {
        if (ev.type !== "platform_service_progress") return;
        setLiveLogs((prev) => ({
          ...prev,
          [ev.serviceKey]: progressLog(ev.snapshot),
        }));
        if (ev.snapshot.done || !ev.snapshot.running) {
          void load();
        } else {
          setData((prev) => {
            if (!prev) return prev;
            return {
              ...prev,
              services: prev.services.map((s) =>
                s.key === ev.serviceKey
                  ? {
                      ...s,
                      progress: ev.snapshot,
                      lifecycle: {
                        ...s.lifecycle,
                        busy: ev.snapshot.running,
                        label: ev.snapshot.phase || s.lifecycle.label,
                        detail: ev.snapshot.message || s.lifecycle.detail,
                      },
                    }
                  : s,
              ),
            };
          });
        }
      },
      () => void load(),
    );
  }, [load, me.multiTenant, me.isPlatformAdmin]);

  const anyBusy = useMemo(
    () => data?.services.some((s) => s.lifecycle.busy || s.progress?.running) ?? false,
    [data],
  );

  useEffect(() => {
    if (!anyBusy) return;
    const t = setInterval(() => void load(), 3000);
    return () => clearInterval(t);
  }, [anyBusy, load]);

  const configService = useMemo(
    () => data?.services.find((s) => s.key === configKey) ?? null,
    [data, configKey],
  );
  const logService = useMemo(
    () => data?.services.find((s) => s.key === logKey) ?? null,
    [data, logKey],
  );
  const activeLogBody = useMemo(() => {
    if (!logService) return "";
    return (
      containerLogs[logService.key] ||
      liveLogs[logService.key] ||
      progressLog(logService.progress)
    );
  }, [logService, containerLogs, liveLogs]);

  useEffect(() => {
    if (logKey && logPreRef.current && activeLogBody) {
      logPreRef.current.scrollTop = logPreRef.current.scrollHeight;
    }
  }, [logKey, activeLogBody]);

  async function runAction(key: string, path: string, body?: unknown) {
    if (!data?.canManage) return;
    if (path === "disable" || path === "stop" || path === "restart") {
      const action = path === "disable" ? "停用" : path === "restart" ? "重启" : "停止";
      const name = data.services.find((service) => service.key === key)?.name;
      if (!(await confirm({ title: `${action}${name || "服务"}？`, description: "依赖此服务的请求将中断。", confirmLabel: action }))) return;
    }
    setActionKey(key);
    try {
      await api(`/api/platform-services/${key}/${path}`, {
        method: "POST",
        ...(body !== undefined ? { json: body } : {}),
      });
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
      await load();
    } finally {
      setActionKey(null);
    }
  }

  async function fetchLogs(key: string) {
    setLogRefreshing(true);
    try {
      const res = await api<{ logs: string }>(
        `/api/platform-services/${key}/logs?tail=200`,
      );
      const raw = (res as { logs: unknown }).logs;
      const text =
        typeof raw === "string"
          ? raw
          : raw && typeof raw === "object"
            ? Object.entries(raw as Record<string, string>)
                .map(([k, v]) => `--- ${k} ---\n${v}`)
                .join("\n")
            : "";
      setContainerLogs((p) => ({ ...p, [key]: text || "(empty)" }));
      setLogKey(key);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setLogRefreshing(false);
    }
  }

  async function saveConfig(key: string) {
    const d = drafts[key];
    if (!d) return;
    if (!data?.canManage) return;
    setActionKey(key);
    try {
      const hostPort = d.hostPort.trim() ? Number(d.hostPort) : undefined;
      await api(`/api/platform-services/${key}`, {
        method: "PATCH",
        json: {
          config: {
            hostPort: Number.isFinite(hostPort) ? hostPort : undefined,
            image: d.image.trim() || undefined,
          },
        },
      });
      toast.success("已保存");
      setConfigKey(null);
      await load();
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setActionKey(null);
    }
  }

  if (forbidden || (me.multiTenant && !me.isPlatformAdmin)) {
    return (
      <SettingsHeader title="自托管服务" description="仅主机管理员可管理 Docker 服务。" />
    );
  }

  if (!data && failed) return <Button variant="outline" onClick={() => void load()}>重新加载服务</Button>;
  if (!data) {
    return <PageLoading />;
  }

  const configDraft = configService
    ? (drafts[configService.key] ?? { hostPort: "", image: "" })
    : { hostPort: "", image: "" };
  const configBusy = Boolean(
    configService &&
      (actionKey === configService.key ||
        configService.lifecycle.busy ||
        configService.progress?.running),
  );

  return (
    <div className="settings-page">
      <SettingsHeader
        title="自托管服务"
        actions={
          <Button size="sm" variant="outline" onClick={() => void load()}>
            <RefreshCw className="size-3.5" />
            刷新
          </Button>
        }
      />

      {!data.services.length ? <p className="text-sm text-muted-foreground">暂无自托管服务</p> : null}
      {data.services.length > 0 && <SettingsSection contentClassName="space-y-6">
        {data.services.map((s) => {
          const lc = s.lifecycle;
          const busy = Boolean(actionKey === s.key || lc.busy || s.progress?.running);
          const progressText = liveLogs[s.key] || progressLog(s.progress);
          const d = drafts[s.key] ?? { hostPort: "", image: "" };
          const actions = new Set(lc.actions);
          const hasContainer = s.containers.some((c) => c.dockerId);
          const canViewLogs = Boolean(hasContainer || progressText || containerLogs[s.key]);

          return (
            <section key={s.key}>
              {busy ? (
                <div className="mb-3">
                  <ProgressLinear
                    flush
                    indeterminate={(s.progress?.percent ?? 0) < 8}
                    value={s.progress?.percent || null}
                  />
                </div>
              ) : null}

              <div className="flex flex-wrap items-start justify-between gap-3">
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="text-base font-medium">{s.name}</h2>
                    <span className={lc.tone === "danger" ? "text-sm text-destructive" : "text-[13px] text-muted-foreground"}>{lc.label}</span>
                  </div>
                  {s.description && <p className="text-[13px] text-muted-foreground">{s.description}</p>}
                  {(lc.detail || s.endpointUrl) && (!lc.detail || lc.detail !== s.lastError) && (
                    <p className="text-[13px] text-muted-foreground">{lc.detail || s.endpointUrl}</p>
                  )}
                  {s.lastError && lc.state === "failed" ? (
                    <p className="text-xs text-destructive">{s.lastError}</p>
                  ) : null}
                </div>

                {data.canManage && <div className="flex flex-wrap items-center gap-2">
                  {(actions.has("deploy") ||
                    actions.has("start") ||
                    actions.has("retry")) && (
                    <Button
                      size="sm"
                      disabled={busy}
                      onClick={() =>
                        void runAction(
                          s.key,
                          actions.has("deploy") || actions.has("retry")
                            ? "deploy"
                            : "start",
                          d.image.trim() ? { image: d.image.trim() } : undefined,
                        )
                      }
                    >
                      {busy && actionKey === s.key ? (
                        <Loader2 className="size-3.5 animate-spin" />
                      ) : null}
                      {lc.state === "failed"
                        ? "重试"
                        : lc.state === "ready"
                          ? "启动"
                          : "部署"}
                    </Button>
                  )}
                  {actions.has("stop") && (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy}
                      onClick={() => void runAction(s.key, "stop")}
                    >
                      停止
                    </Button>
                  )}
                  {actions.has("restart") && (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy}
                      onClick={() => void runAction(s.key, "restart")}
                    >
                      重启
                    </Button>
                  )}
                  {actions.has("upgrade") && (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={busy}
                      onClick={() => void runAction(s.key, "upgrade")}
                    >
                      <ArrowUpCircle className="size-3.5" />
                      升级
                    </Button>
                  )}
                  {actions.has("health") && (
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={busy}
                      onClick={() => void runAction(s.key, "health")}
                    >
                      检查
                    </Button>
                  )}
                  {actions.has("disable") && (
                    <Button
                      size="sm"
                      variant="ghost"
                      disabled={busy}
                      onClick={() => void runAction(s.key, "disable")}
                    >
                      停用
                    </Button>
                  )}
                  {canViewLogs && (
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => {
                        setLogKey(s.key);
                        if (hasContainer) {
                          void fetchLogs(s.key);
                        }
                      }}
                    >
                      <ScrollText className="size-3.5" />
                      日志
                    </Button>
                  )}
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => setConfigKey(s.key)}
                  >
                    镜像/端口
                  </Button>
                </div>}
              </div>
            </section>
          );
        })}
      </SettingsSection>}
      {!me.multiTenant && data.canManage ? <PlatformTransactionalEmailPanel /> : null}

      <Dialog
        open={Boolean(configService)}
        onOpenChange={(open) => {
          if (!open && !configBusy) setConfigKey(null);
        }}
      >
        <SettingsDialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>
              {configService?.name} 镜像与端口
            </DialogTitle>
            <DialogDescription className="sr-only">
              配置容器镜像与主机端口映射
            </DialogDescription>
          </DialogHeader>

          {configService ? (
            <div className="space-y-3">
              <div className="space-y-2">
                <Label htmlFor="platform-service-image">镜像</Label>
                <Input
                  id="platform-service-image"
                  className="font-mono text-xs"
                  value={configDraft.image}
                  placeholder={configService.catalogDefaultImage}
                  onChange={(e) =>
                    setDrafts((prev) => ({
                      ...prev,
                      [configService.key]: {
                        ...configDraft,
                        image: e.target.value,
                      },
                    }))
                  }
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="platform-service-port">主机端口</Label>
                <Input
                  id="platform-service-port"
                  className="font-mono text-xs"
                  value={configDraft.hostPort}
                  placeholder={
                    configService.catalogDefaultHostPort != null
                      ? String(configService.catalogDefaultHostPort)
                      : ""
                  }
                  onChange={(e) =>
                    setDrafts((prev) => ({
                      ...prev,
                      [configService.key]: {
                        ...configDraft,
                        hostPort: e.target.value,
                      },
                    }))
                  }
                />
              </div>
              <p className="text-xs text-muted-foreground">
                保存后需手动重新部署。
              </p>
            </div>
          ) : null}

          <DialogFooter>
            <Button
              variant="outline"
              disabled={configBusy}
              onClick={() => setConfigKey(null)}
            >
              取消
            </Button>
            <Button
              disabled={configBusy}
              onClick={() => configService && void saveConfig(configService.key)}
            >
              {configBusy ? <Loader2 className="size-3.5 animate-spin" /> : null}
              保存
            </Button>
          </DialogFooter>
        </SettingsDialogContent>
      </Dialog>

      <Dialog
        open={Boolean(logService)}
        onOpenChange={(open) => {
          if (!open) setLogKey(null);
        }}
      >
        <SettingsDialogContent className="sm:max-w-2xl">
          <DialogHeader>
            <DialogTitle>{logService?.name} 运行日志</DialogTitle>
            <DialogDescription className="sr-only">
              查看服务部署与容器运行日志
            </DialogDescription>
          </DialogHeader>

          <pre
            ref={logPreRef}
            className="max-h-[60vh] overflow-auto rounded-[6px] bg-muted p-3 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all"
          >
            {activeLogBody || "暂无日志输出"}
          </pre>

          <DialogFooter>
            <Button variant="outline" onClick={() => setLogKey(null)}>
              取消
            </Button>
            <Button
              disabled={logRefreshing}
              onClick={() => {
                if (!logService) return;
                if (logService.containers.some((c) => c.dockerId)) {
                  void fetchLogs(logService.key);
                } else {
                  void load();
                }
              }}
            >
              {logRefreshing ? (
                <Loader2 className="size-3.5 animate-spin" />
              ) : (
                <RefreshCw className="size-3.5" />
              )}
              刷新
            </Button>
          </DialogFooter>
        </SettingsDialogContent>
      </Dialog>
    </div>
  );
}
