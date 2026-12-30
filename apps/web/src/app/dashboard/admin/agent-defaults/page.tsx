"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { api } from "@/lib/api";
import { errorMessage } from "@/lib/admin";
import { useAutoSave } from "@/hooks/use-auto-save";
import {
  PageHeader,
  PageShell,
  SettingsLoadError,
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
  switchLabelHidden,
} from "@/components/settings-shell";
import { PageLoading } from "@/components/ui/progress-linear";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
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

type ServiceKind = "search-engine" | "fetch-backend";
type Option = { value: string; label: string };

function OptionSelect({
  id,
  value,
  options,
  onChange,
}: {
  id: string;
  value: string;
  options: Option[];
  onChange: (value: string) => void;
}) {
  return (
    <Select value={value} onValueChange={onChange}>
      <SelectTrigger id={id} className="w-56" />
      <SelectContent>
        {options.map((opt, i) => (
          <SelectItem key={opt.value} index={i} value={opt.value}>
            {opt.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  );
}

/** SaaS-only — stripped from OSS builds. */
export default function AdminAgentDefaultsPage() {
  const [defaults, setDefaults] = useState<AgentDefaults | null>(null);
  const [managedServices, setManagedServices] = useState<ManagedService[]>([]);
  const [catalog, setCatalog] = useState<WebCatalog | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState<string | null>(null);
  const [attempt, setAttempt] = useState(0);

  // The latest local state: the endpoint takes the whole object, so every save sends it.
  const latest = useRef<AgentDefaults | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setLoadError(null);
    void (async () => {
      try {
        const [d, managed, cat] = await Promise.all([
          api<AgentDefaults>("/api/admin/agent-defaults"),
          api<{ services: ManagedService[] }>("/api/platform-services"),
          api<WebCatalog>("/api/capabilities"),
        ]);
        if (cancelled) return;
        latest.current = d;
        setDefaults(d);
        setManagedServices(managed.services.filter((s) => s.mode !== "disabled"));
        setCatalog(cat);
      } catch (err) {
        if (!cancelled) setLoadError(errorMessage(err));
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [attempt]);

  const autosave = useAutoSave<{ dirty: true }>(async () => {
    const sent = latest.current;
    if (!sent) return;
    const saved = await api<AgentDefaults>("/api/admin/agent-defaults", {
      method: "PUT",
      json: sent,
    });
    // Take the server's copy only if nothing changed while it was saving.
    if (latest.current === sent) {
      latest.current = saved;
      setDefaults(saved);
    }
  });

  function update(change: (current: AgentDefaults) => AgentDefaults) {
    if (!latest.current) return;
    const next = change(latest.current);
    latest.current = next;
    setDefaults(next);
    autosave.saveNow({ dirty: true });
  }

  /** 每种能力最多选一个平台托管服务 */
  function setAutoService(kind: ServiceKind, next: string) {
    update((current) => {
      const without = current.autoManagedServices.filter((key) => {
        const svc = managedServices.find((s) => s.key === key);
        return svc?.mapsTo?.kind !== kind;
      });
      return { ...current, autoManagedServices: next ? [...without, next] : without };
    });
  }

  function autoServiceFor(kind: ServiceKind): string {
    return (
      defaults?.autoManagedServices.find((key) => {
        const svc = managedServices.find((s) => s.key === key);
        return svc?.mapsTo?.kind === kind;
      }) ?? ""
    );
  }

  const searchEngineOptions = useMemo(() => {
    const opts: Option[] = [{ value: FOLLOW_WEB_VALUE, label: "跟随网页配置" }];
    for (const item of catalog?.webSearch.engines ?? []) {
      const isAuto = managedServices.some(
        (s) =>
          s.mapsTo?.kind === "search-engine" &&
          s.mapsTo.id === item.id &&
          defaults?.autoManagedServices.includes(s.key),
      );
      opts.push({ value: item.id, label: isAuto ? "Zakura 自动" : item.name });
    }
    if (defaults?.searchEngine && !opts.some((o) => o.value === defaults.searchEngine)) {
      opts.push({ value: defaults.searchEngine, label: defaults.searchEngine });
    }
    return opts;
  }, [catalog, managedServices, defaults?.autoManagedServices, defaults?.searchEngine]);

  const fetchBackendOptions = useMemo(() => {
    const opts: Option[] = [{ value: FOLLOW_WEB_VALUE, label: "跟随网页配置" }];
    for (const item of catalog?.webFetch.backends ?? []) {
      const isAuto = managedServices.some(
        (s) =>
          s.mapsTo?.kind === "fetch-backend" &&
          s.mapsTo.id === item.id &&
          defaults?.autoManagedServices.includes(s.key),
      );
      opts.push({ value: item.id, label: isAuto ? "Zakura 自动" : item.name });
    }
    if (defaults?.fetchBackend && !opts.some((o) => o.value === defaults.fetchBackend)) {
      opts.push({ value: defaults.fetchBackend, label: defaults.fetchBackend });
    }
    return opts;
  }, [catalog, managedServices, defaults?.autoManagedServices, defaults?.fetchBackend]);

  const autoOptions = (kind: ServiceKind): Option[] => [
    { value: NONE_SERVICE_VALUE, label: "不提供" },
    ...managedServices
      .filter((s) => s.mapsTo?.kind === kind)
      .map((s) => ({ value: s.key, label: s.healthStatus === "healthy" ? `${s.name}（健康）` : s.name })),
  ];

  const header = (
    <PageHeader
      title="默认网页服务"
      description="Agent 默认使用的网页搜索与抓取。"
      actions={<SettingsSaveIndicator status={autosave.status} error={autosave.error} />}
    />
  );

  if (loading) {
    return (
      <PageShell width="narrow">
        {header}
        <PageLoading rows={6} />
      </PageShell>
    );
  }
  if (loadError || !defaults) {
    return (
      <PageShell width="narrow">
        {header}
        <SettingsLoadError
          label="默认网页服务"
          error={loadError ?? "加载失败"}
          onRetry={() => setAttempt((n) => n + 1)}
        />
      </PageShell>
    );
  }

  return (
    <PageShell width="narrow">
      {header}

      <SettingsSection title="网页搜索">
        <SettingsRow label="默认启用" description="Agent 默认可以搜索网页。">
          <Switch
            label="默认启用网页搜索"
            className={switchLabelHidden}
            checked={defaults.webSearchEnabled}
            onToggle={() => update((d) => ({ ...d, webSearchEnabled: !d.webSearchEnabled }))}
          />
        </SettingsRow>
        <SettingsRow htmlFor="platform-default-search" label="搜索引擎">
          <OptionSelect
            id="platform-default-search"
            value={defaults.searchEngine || FOLLOW_WEB_VALUE}
            options={searchEngineOptions}
            onChange={(value) =>
              update((d) => ({ ...d, searchEngine: !value || value === FOLLOW_WEB_VALUE ? null : value }))
            }
          />
        </SettingsRow>
      </SettingsSection>

      <SettingsSection title="网页抓取">
        <SettingsRow label="默认启用" description="Agent 默认可以读取网页内容。">
          <Switch
            label="默认启用网页抓取"
            className={switchLabelHidden}
            checked={defaults.webFetchEnabled}
            onToggle={() => update((d) => ({ ...d, webFetchEnabled: !d.webFetchEnabled }))}
          />
        </SettingsRow>
        <SettingsRow htmlFor="platform-default-fetch" label="抓取后端">
          <OptionSelect
            id="platform-default-fetch"
            value={defaults.fetchBackend || FOLLOW_WEB_VALUE}
            options={fetchBackendOptions}
            onChange={(value) =>
              update((d) => ({ ...d, fetchBackend: !value || value === FOLLOW_WEB_VALUE ? null : value }))
            }
          />
        </SettingsRow>
      </SettingsSection>

      <SettingsSection title="Zakura 自动" description="团队选择「Zakura 自动」时使用以下服务。">
        {managedServices.length ? (
          <>
            <SettingsRow htmlFor="platform-auto-search" label="搜索服务">
              <OptionSelect
                id="platform-auto-search"
                value={autoServiceFor("search-engine") || NONE_SERVICE_VALUE}
                options={autoOptions("search-engine")}
                onChange={(value) =>
                  setAutoService("search-engine", !value || value === NONE_SERVICE_VALUE ? "" : value)
                }
              />
            </SettingsRow>
            <SettingsRow htmlFor="platform-auto-fetch" label="抓取服务">
              <OptionSelect
                id="platform-auto-fetch"
                value={autoServiceFor("fetch-backend") || NONE_SERVICE_VALUE}
                options={autoOptions("fetch-backend")}
                onChange={(value) =>
                  setAutoService("fetch-backend", !value || value === NONE_SERVICE_VALUE ? "" : value)
                }
              />
            </SettingsRow>
          </>
        ) : (
          <SettingsRow label="没有可用的服务" description="请先在「自托管服务」中部署或接入服务。" />
        )}
      </SettingsSection>
    </PageShell>
  );
}
