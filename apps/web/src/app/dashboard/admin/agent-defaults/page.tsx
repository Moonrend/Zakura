"use client";

import { useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { SettingsHeader, SettingsSection, SettingsRow } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";

const FOLLOW_WEB_VALUE = "__follow_web__";
const NONE_SERVICE_VALUE = "__none__";

type AgentDefaults = {
  webSearchEnabled: boolean;
  webFetchEnabled: boolean;
  searchEngine: string | null;
  fetchBackend: string | null;
  autoManagedServices: string[];
};

type ManagedService = {
  key: string;
  name: string;
  description: string;
  mode: string;
  healthStatus: string;
  mapsTo?: { kind: string; id: string };
};

type WebCatalog = {
  webSearch: { engines: Array<{ id: string; name: string }> };
  webFetch: { backends: Array<{ id: string; name: string }> };
};

/** SaaS-only — stripped from OSS builds. */
export default function AdminAgentDefaultsPage() {
  const [defaults, setDefaults] = useState<AgentDefaults | null>(null);
  const [managedServices, setManagedServices] = useState<ManagedService[]>([]);
  const [catalog, setCatalog] = useState<WebCatalog | null>(null);
  const [loading, setLoading] = useState(true);
  const [attempt, setAttempt] = useState(0);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    void (async () => {
      try {
        const [d, managed, cat] = await Promise.all([
          api<AgentDefaults>("/api/admin/agent-defaults"),
          api<{ services: ManagedService[] }>("/api/platform-services"),
          api<WebCatalog>("/api/capabilities"),
        ]);
        if (cancelled) return;
        setDefaults(d);
        setManagedServices(managed.services.filter((s) => s.mode !== "disabled"));
        setCatalog(cat);
      } catch (err) {
        if (!cancelled) toast.error(err instanceof Error ? err.message : String(err));
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [attempt]);

  async function save() {
    if (!defaults) return;
    setSaving(true);
    try {
      setDefaults(
        await api<AgentDefaults>("/api/admin/agent-defaults", {
          method: "PUT",
          json: defaults,
        }),
      );
      toast.success("默认网页服务配置已保存");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setSaving(false);
    }
  }

  /** 每种能力最多选一个平台托管服务 */
  function setAutoService(kind: "search-engine" | "fetch-backend", next: string) {
    setDefaults((current) => {
      if (!current) return current;
      const without = current.autoManagedServices.filter((key) => {
        const svc = managedServices.find((s) => s.key === key);
        return svc?.mapsTo?.kind !== kind;
      });
      return {
        ...current,
        autoManagedServices: next ? [...without, next] : without,
      };
    });
  }

  function autoServiceFor(kind: "search-engine" | "fetch-backend"): string {
    return (
      defaults?.autoManagedServices.find((key) => {
        const svc = managedServices.find((s) => s.key === key);
        return svc?.mapsTo?.kind === kind;
      }) ?? ""
    );
  }

  const searchEngineOptions = useMemo(() => {
    const opts: Array<{ value: string; label: string }> = [
      { value: FOLLOW_WEB_VALUE, label: "跟随网页配置" },
    ];
    for (const item of catalog?.webSearch.engines ?? []) {
      const isAuto = managedServices.some(
        (s) =>
          s.mapsTo?.kind === "search-engine" &&
          s.mapsTo.id === item.id &&
          defaults?.autoManagedServices.includes(s.key),
      );
      opts.push({
        value: item.id,
        label: isAuto ? "Zakura 自动" : item.name,
      });
    }
    if (
      defaults?.searchEngine &&
      !opts.some((o) => o.value === defaults.searchEngine)
    ) {
      opts.push({
        value: defaults.searchEngine,
        label: defaults.searchEngine,
      });
    }
    return opts;
  }, [catalog, managedServices, defaults?.autoManagedServices, defaults?.searchEngine]);

  const fetchBackendOptions = useMemo(() => {
    const opts: Array<{ value: string; label: string }> = [
      { value: FOLLOW_WEB_VALUE, label: "跟随网页配置" },
    ];
    for (const item of catalog?.webFetch.backends ?? []) {
      const isAuto = managedServices.some(
        (s) =>
          s.mapsTo?.kind === "fetch-backend" &&
          s.mapsTo.id === item.id &&
          defaults?.autoManagedServices.includes(s.key),
      );
      opts.push({
        value: item.id,
        label: isAuto ? "Zakura 自动" : item.name,
      });
    }
    if (
      defaults?.fetchBackend &&
      !opts.some((o) => o.value === defaults.fetchBackend)
    ) {
      opts.push({
        value: defaults.fetchBackend,
        label: defaults.fetchBackend,
      });
    }
    return opts;
  }, [catalog, managedServices, defaults?.autoManagedServices, defaults?.fetchBackend]);

  const autoSearchOptions = useMemo(() => {
    const opts: Array<{ value: string; label: string }> = [
      { value: NONE_SERVICE_VALUE, label: "不提供" },
    ];
    for (const service of managedServices) {
      if (service.mapsTo?.kind === "search-engine") {
        opts.push({
          value: service.key,
          label: `${service.name}${service.healthStatus === "healthy" ? " · 健康" : ""}`,
        });
      }
    }
    return opts;
  }, [managedServices]);

  const autoFetchOptions = useMemo(() => {
    const opts: Array<{ value: string; label: string }> = [
      { value: NONE_SERVICE_VALUE, label: "不提供" },
    ];
    for (const service of managedServices) {
      if (service.mapsTo?.kind === "fetch-backend") {
        opts.push({
          value: service.key,
          label: `${service.name}${service.healthStatus === "healthy" ? " · 健康" : ""}`,
        });
      }
    }
    return opts;
  }, [managedServices]);

  if (loading) return <PageLoading />;
  if (!defaults) return <Button variant="outline" onClick={() => setAttempt(attempt + 1)}>重新加载默认配置</Button>;

  const activeAutoSearch = autoServiceFor("search-engine");
  const activeAutoFetch = autoServiceFor("fetch-backend");

  return (
    <div className="settings-page">
      <SettingsHeader
        title="默认网页服务"
        actions={
          <Button onClick={() => void save()} disabled={saving}>
            {saving ? "保存中…" : "保存"}
          </Button>
        }
      />

      <SettingsSection>
        <div className="space-y-0.5">
          <SettingsRow htmlFor="search-enabled" label="默认启用网页搜索">
            <Switch id="search-enabled"
              checked={defaults.webSearchEnabled}
              onCheckedChange={(v) =>
                setDefaults((d) => d && { ...d, webSearchEnabled: v })
              }
            />
          </SettingsRow>
          <SettingsRow htmlFor="fetch-enabled" label="默认启用网页抓取">
            <Switch id="fetch-enabled"
              checked={defaults.webFetchEnabled}
              onCheckedChange={(v) =>
                setDefaults((d) => d && { ...d, webFetchEnabled: v })
              }
            />
          </SettingsRow>
        </div>

        <div className="grid gap-3 pt-2 sm:grid-cols-2">
          <div className="space-y-2">
            <Label htmlFor="platform-default-search">默认搜索引擎</Label>
            <Select
              value={defaults.searchEngine || FOLLOW_WEB_VALUE}
              items={searchEngineOptions}
              onValueChange={(value) =>
                setDefaults(
                  (d) =>
                    d && {
                      ...d,
                      searchEngine:
                        !value || value === FOLLOW_WEB_VALUE ? null : value,
                    },
                )
              }
            >
              <SelectTrigger id="platform-default-search" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {searchEngineOptions.map((opt) => (
                  <SelectItem key={opt.value} value={opt.value}>
                    {opt.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-2">
            <Label htmlFor="platform-default-fetch">默认抓取后端</Label>
            <Select
              value={defaults.fetchBackend || FOLLOW_WEB_VALUE}
              items={fetchBackendOptions}
              onValueChange={(value) =>
                setDefaults(
                  (d) =>
                    d && {
                      ...d,
                      fetchBackend:
                        !value || value === FOLLOW_WEB_VALUE ? null : value,
                    },
                )
              }
            >
              <SelectTrigger id="platform-default-fetch" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {fetchBackendOptions.map((opt) => (
                  <SelectItem key={opt.value} value={opt.value}>
                    {opt.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>
      </SettingsSection>

      <SettingsSection
        title="Zakura 自动"
        description="团队选择「Zakura 自动」时使用以下服务。"
      >
        {managedServices.length ? (
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="space-y-2">
              <Label htmlFor="platform-auto-search">搜索服务</Label>
              <Select
                value={activeAutoSearch || NONE_SERVICE_VALUE}
                items={autoSearchOptions}
                onValueChange={(value) =>
                  setAutoService(
                    "search-engine",
                    !value || value === NONE_SERVICE_VALUE ? "" : value,
                  )
                }
              >
                <SelectTrigger id="platform-auto-search" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {autoSearchOptions.map((opt) => (
                    <SelectItem key={opt.value} value={opt.value}>
                      {opt.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <div className="space-y-2">
              <Label htmlFor="platform-auto-fetch">抓取服务</Label>
              <Select
                value={activeAutoFetch || NONE_SERVICE_VALUE}
                items={autoFetchOptions}
                onValueChange={(value) =>
                  setAutoService(
                    "fetch-backend",
                    !value || value === NONE_SERVICE_VALUE ? "" : value,
                  )
                }
              >
                <SelectTrigger id="platform-auto-fetch" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {autoFetchOptions.map((opt) => (
                    <SelectItem key={opt.value} value={opt.value}>
                      {opt.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          </div>
        ) : (
          <p className="text-xs text-muted-foreground">
            请先在「自托管服务」中部署或接入服务。
          </p>
        )}
      </SettingsSection>
    </div>
  );
}
