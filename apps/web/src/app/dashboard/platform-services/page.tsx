"use client";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import { MoreHorizontal, RefreshCw } from "lucide-react";
import { api } from "@/lib/api";
import { useMe } from "@/components/me-context";
import {
  subscribePlatformEvents,
  type PlatformServiceProgressSnapshot,
} from "@/lib/platform-events";
import {
  EmptyState, ListGroup, PageHeader, PageShell, SettingsLoadError, SettingsRow, SettingsSection,
} from "@/components/settings-shell";
import { PlatformTransactionalEmailPanel } from "@/components/platform-transactional-email-panel";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { MenuItem } from "@/components/ui/menu-item";
import { Tooltip } from "@/components/ui/tooltip";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { PageLoading } from "@/components/ui/progress-linear";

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
    if (path === "disable" || path === "stop" || path === "restart" || path === "upgrade") {
      const action = path === "disable" ? "停用" : path === "restart" ? "重启" : path === "upgrade" ? "升级" : "停止";
      const name = data.services.find((service) => service.key === key)?.name;
      if (!(await confirm({ title: `${action}${name || "服务"}？`, description: "依赖此服务的请求将中断。", confirmLabel: action, destructive: path !== "upgrade" }))) return;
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
      <PageShell width="narrow">
        <PageHeader title="自托管服务" description="仅主机管理员可管理 Docker 服务。" />
      </PageShell>
    );
  }

  const header = (
    <PageHeader
      title="自托管服务"
      description="在这台主机上用 Docker 运行的平台服务。"
      actions={data ? (
        <Button variant="secondary" leadingIcon={RefreshCw} onClick={() => void load()}>刷新</Button>
      ) : null}
    />
  );

  if (!data) {
    return (
      <PageShell width="narrow">
        {header}
        {failed
          ? <SettingsLoadError label="自托管服务" error="未能加载服务列表。" onRetry={() => void load()} />
          : <PageLoading />}
      </PageShell>
    );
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
    <PageShell width="narrow">
      {header}

      <SettingsSection title="服务" plain={!data.services.length}>
        {!data.services.length ? (
          <ListGroup><EmptyState title="暂无自托管服务" /></ListGroup>
        ) : data.services.map((s) => {
          const lc = s.lifecycle;
          const busy = Boolean(actionKey === s.key || lc.busy || s.progress?.running);
          const progressText = liveLogs[s.key] || progressLog(s.progress);
          const d = drafts[s.key] ?? { hostPort: "", image: "" };
          const actions = new Set(lc.actions);
          const hasContainer = s.containers.some((c) => c.dockerId);
          const canViewLogs = Boolean(hasContainer || progressText || containerLogs[s.key]);
          const percent = busy && s.progress?.percent ? `（${Math.round(s.progress.percent)}%）` : "";
          const detail = (lc.detail || s.endpointUrl) && (!lc.detail || lc.detail !== s.lastError) ? lc.detail || s.endpointUrl : "";
          const start = actions.has("deploy") || actions.has("start") || actions.has("retry");
          type MenuAction = { label: string; run: () => void; disabled?: boolean; destructive?: boolean };
          const menu: MenuAction[] = ([
            actions.has("stop") && { label: "停止", run: () => void runAction(s.key, "stop"), disabled: busy },
            actions.has("restart") && { label: "重启", run: () => void runAction(s.key, "restart"), disabled: busy },
            actions.has("upgrade") && { label: "升级", run: () => void runAction(s.key, "upgrade"), disabled: busy },
            actions.has("health") && { label: "检查健康状态", run: () => void runAction(s.key, "health"), disabled: busy },
            canViewLogs && { label: "查看日志", run: () => {
              setLogKey(s.key);
              if (hasContainer) void fetchLogs(s.key);
            } },
            { label: "镜像与端口", run: () => setConfigKey(s.key) },
            actions.has("disable") && { label: "停用", run: () => void runAction(s.key, "disable"), disabled: busy, destructive: true },
          ] as (MenuAction | false)[]).filter((item): item is MenuAction => Boolean(item));

          return (
            <SettingsRow key={s.key} label={s.name} description={<>
              {s.description ? <span className="block">{s.description}</span> : null}
              {detail ? <span className="block wrap-anywhere">{detail}{percent}</span> : null}
              {s.lastError && lc.state === "failed" ? (
                <span role="alert" className="block text-destructive wrap-anywhere">{s.lastError}</span>
              ) : null}
            </>}>
              <span role="status" className={lc.tone === "danger" ? "text-body text-destructive" : "text-body text-muted-foreground"}>
                {lc.label}{!detail ? percent : ""}
              </span>
              {data.canManage && (
                <>
                  {start && (
                    <Button
                      variant="secondary"
                      size="compact"
                      loading={busy && actionKey === s.key}
                      disabled={busy}
                      onClick={() =>
                        void runAction(
                          s.key,
                          actions.has("deploy") || actions.has("retry") ? "deploy" : "start",
                          d.image.trim() ? { image: d.image.trim() } : undefined,
                        )
                      }
                    >
                      {lc.state === "failed" ? "重试" : lc.state === "ready" ? "启动" : "部署"}
                    </Button>
                  )}
                  <DropdownMenu size="compact">
                    <Tooltip content="更多操作">
                      <DropdownTrigger render={
                        <Button variant="ghost" size="icon-compact" aria-label={`更多操作，${s.name}`}><MoreHorizontal /></Button>
                      } />
                    </Tooltip>
                    <DropdownContent align="end">
                      {menu.map((item, index) => (
                        <MenuItem key={item.label} index={index} label={item.label} disabled={item.disabled}
                          destructive={item.destructive} onSelect={item.run} />
                      ))}
                    </DropdownContent>
                  </DropdownMenu>
                </>
              )}
            </SettingsRow>
          );
        })}
      </SettingsSection>
      {!me.multiTenant && data.canManage ? <PlatformTransactionalEmailPanel /> : null}

      <Dialog
        open={Boolean(configService)}
        onOpenChange={(open) => {
          if (!open && !configBusy) setConfigKey(null);
        }}
      >
        <DialogContent>
          {configService ? (
            <form onSubmit={(event) => { event.preventDefault(); if (!configBusy) void saveConfig(configService.key); }}>
              <DialogHeader>
                <DialogTitle className="pr-7 wrap-anywhere">{configService.name} 镜像与端口</DialogTitle>
                <DialogDescription>保存后重新部署才会生效。</DialogDescription>
              </DialogHeader>
              <div className="flex flex-col gap-4">
                <Field>
                  <FieldLabel htmlFor="platform-service-image">镜像</FieldLabel>
                  <Input
                    id="platform-service-image"
                    className="font-mono"
                    value={configDraft.image}
                    placeholder={configService.catalogDefaultImage}
                    onChange={(e) =>
                      setDrafts((prev) => ({
                        ...prev,
                        [configService.key]: { ...configDraft, image: e.target.value },
                      }))
                    }
                  />
                  <FieldDescription>留空使用默认镜像。</FieldDescription>
                </Field>
                <Field>
                  <FieldLabel htmlFor="platform-service-port">主机端口</FieldLabel>
                  <Input
                    id="platform-service-port"
                    className="font-mono"
                    inputMode="numeric"
                    value={configDraft.hostPort}
                    placeholder={
                      configService.catalogDefaultHostPort != null
                        ? String(configService.catalogDefaultHostPort)
                        : ""
                    }
                    onChange={(e) =>
                      setDrafts((prev) => ({
                        ...prev,
                        [configService.key]: { ...configDraft, hostPort: e.target.value },
                      }))
                    }
                  />
                </Field>
              </div>
              <DialogFooter>
                <Button type="button" variant="secondary" disabled={configBusy} onClick={() => setConfigKey(null)}>
                  取消
                </Button>
                <Button type="submit" loading={configBusy}>保存</Button>
              </DialogFooter>
            </form>
          ) : null}
        </DialogContent>
      </Dialog>

      <Dialog
        open={Boolean(logService)}
        onOpenChange={(open) => {
          if (!open) setLogKey(null);
        }}
      >
        <DialogContent size="xl">
          <DialogHeader>
            <DialogTitle className="pr-7 wrap-anywhere">{logService?.name} 运行日志</DialogTitle>
            <DialogDescription className="sr-only">查看服务部署与容器运行日志</DialogDescription>
          </DialogHeader>

          <pre
            ref={logPreRef}
            className="max-h-[60vh] overflow-auto rounded-[4px] border border-border p-3 font-mono text-caption whitespace-pre-wrap break-all"
          >
            {activeLogBody || "暂无日志输出"}
          </pre>

          <DialogFooter>
            <Button variant="secondary" onClick={() => setLogKey(null)}>关闭</Button>
            <Button
              variant="secondary"
              leadingIcon={RefreshCw}
              loading={logRefreshing}
              onClick={() => {
                if (!logService) return;
                if (logService.containers.some((c) => c.dockerId)) {
                  void fetchLogs(logService.key);
                } else {
                  void load();
                }
              }}
            >
              刷新
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </PageShell>
  );
}
