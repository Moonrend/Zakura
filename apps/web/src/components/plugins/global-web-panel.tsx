"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import { Cloud, ExternalLink, Plus, Trash2 } from "lucide-react";
import { api } from "@/lib/api";
import { useAutoSave } from "@/hooks/use-auto-save";
import {
  SettingsSaveIndicator,
} from "@/components/settings-shell";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Card } from "@/components/ui/card";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { PageLoading } from "@/components/ui/progress-linear";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";

type ExtraField = {
  key: string;
  title: string;
  secret?: boolean;
  placeholder?: string;
};

type EngineMeta = {
  id: string;
  name: string;
  description: string;
  requiresApiKey: boolean;
  requiresBaseUrl?: boolean;
  extraFields?: ExtraField[];
  docsUrl?: string;
  apiKeyUrl?: string;
  platformServiceKey?: string;
};

type BackendMeta = {
  id: string;
  name: string;
  description: string;
  requiresApiKey: boolean;
  requiresBaseUrl?: boolean;
  docsUrl?: string;
  apiKeyUrl?: string;
  platformServiceKey?: string;
};

type SlotPublic = {
  id: string;
  label?: string;
  usePlatform?: boolean;
  hasApiKey: boolean;
  baseUrl?: string;
  extra?: Record<string, string>;
  /** Local draft only — never echoed from server */
  apiKey?: string;
};

type EngineCfgPublic = {
  enabled: boolean;
  slots: SlotPublic[];
};

type BackendCfgPublic = {
  enabled: boolean;
  slots: SlotPublic[];
};

type SearchConfig = {
  defaultEngine?: string;
  engines: Record<string, EngineCfgPublic>;
};

type FetchConfig = {
  defaultBackend?: string;
  backends: Record<string, BackendCfgPublic>;
};

type ManagedHint = {
  key: string;
  name: string;
  mode: string;
  healthStatus: string;
  mapsTo: { kind: string; id: string };
  endpointUrl?: string | null;
};

type PlatformDefaults = {
  autoManagedServices: string[];
  multiTenant: boolean;
};

type FlatRow = {
  kind: "search" | "fetch";
  serviceId: string;
  serviceName: string;
  slot: SlotPublic;
  meta: EngineMeta | BackendMeta;
  platform?: ManagedHint;
};

type PickerItem =
  | {
      type: "zakura-auto";
      kind: "search" | "fetch";
      serviceId: string;
      platform: ManagedHint;
    }
  | {
      type: "provider";
      kind: "search" | "fetch";
      meta: EngineMeta | BackendMeta;
    };

type AutoSavePatch = {
  search?: SearchConfig;
  fetch?: FetchConfig;
};

function newId() {
  return `s_${Date.now().toString(36)}_${Math.random().toString(36).slice(2, 8)}`;
}

function managedFor(
  managed: ManagedHint[],
  kind: "search-engine" | "fetch-backend",
  id: string,
) {
  return managed.find((m) => m.mapsTo.kind === kind && m.mapsTo.id === id);
}

const ZAKURA_AUTO_NAME = "Zakura 自动";

function isZakuraAutoOnly(slots: SlotPublic[] | undefined): boolean {
  const list = slots ?? [];
  return list.length > 0 && list.every((s) => s.usePlatform);
}

function serviceDisplayName(
  metaName: string,
  slots: SlotPublic[] | undefined,
): string {
  return isZakuraAutoOnly(slots) ? ZAKURA_AUTO_NAME : metaName;
}

function collectSavedKeySlotIds(
  groups: Record<string, { slots?: SlotPublic[] }>,
): Set<string> {
  const ids = new Set<string>();
  for (const cfg of Object.values(groups)) {
    for (const slot of cfg?.slots ?? []) {
      if (slot.apiKey?.trim()) ids.add(slot.id);
    }
  }
  return ids;
}

export function GlobalWebPanel({
  onChanged,
}: {
  onChanged?: () => void;
} = {}) {
  const [engines, setEngines] = useState<EngineMeta[]>([]);
  const [backends, setBackends] = useState<BackendMeta[]>([]);
  const [searchConfig, setSearchConfig] = useState<SearchConfig>({ engines: {} });
  const [fetchConfig, setFetchConfig] = useState<FetchConfig>({ backends: {} });
  const searchConfigRef = useRef<SearchConfig>(searchConfig);
  const fetchConfigRef = useRef<FetchConfig>(fetchConfig);
  searchConfigRef.current = searchConfig;
  fetchConfigRef.current = fetchConfig;

  const [managed, setManaged] = useState<ManagedHint[]>([]);
  const [platformDefaults, setPlatformDefaults] = useState<PlatformDefaults | null>(null);
  const [loaded, setLoaded] = useState(false);

  const [pickerOpen, setPickerOpen] = useState(false);
  const [pickerKind, setPickerKind] = useState<"search" | "fetch">("search");
  const [editRow, setEditRow] = useState<FlatRow | null>(null);

  const multiTenant = platformDefaults?.multiTenant === true;

  const { status, error, schedule, saveNow, flush } = useAutoSave<AutoSavePatch>(
    async (patch) => {
      const tasks: Promise<void>[] = [];
      if (patch.search) {
        const payload = patch.search;
        const savedKeyIds = collectSavedKeySlotIds(payload.engines);
        tasks.push(
          api("/api/capabilities/web-search", {
            method: "PUT",
            json: payload,
          }).then(() => {
            if (savedKeyIds.size === 0) return;
            setSearchConfig((curr) => {
              const nextEngines: Record<string, EngineCfgPublic> = {};
              for (const [id, cfg] of Object.entries(curr.engines)) {
                nextEngines[id] = {
                  ...cfg,
                  slots: (cfg.slots ?? []).map((s) =>
                    savedKeyIds.has(s.id) ? { ...s, hasApiKey: true } : s,
                  ),
                };
              }
              const next = { ...curr, engines: nextEngines };
              searchConfigRef.current = next;
              return next;
            });
          }),
        );
      }
      if (patch.fetch) {
        const payload = patch.fetch;
        const savedKeyIds = collectSavedKeySlotIds(payload.backends);
        tasks.push(
          api("/api/capabilities/web-fetch", {
            method: "PUT",
            json: payload,
          }).then(() => {
            if (savedKeyIds.size === 0) return;
            setFetchConfig((curr) => {
              const nextBackends: Record<string, BackendCfgPublic> = {};
              for (const [id, cfg] of Object.entries(curr.backends)) {
                nextBackends[id] = {
                  ...cfg,
                  slots: (cfg.slots ?? []).map((s) =>
                    savedKeyIds.has(s.id) ? { ...s, hasApiKey: true } : s,
                  ),
                };
              }
              const next = { ...curr, backends: nextBackends };
              fetchConfigRef.current = next;
              return next;
            });
          }),
        );
      }
      await Promise.all(tasks);
      onChanged?.();
    },
    { debounceMs: 500 },
  );

  const [loadError, setLoadError] = useState("");
  const load = useCallback(async () => {
    setLoadError("");
    try {
      const res = await api<{
        webSearch: { engines: EngineMeta[]; config: SearchConfig };
        webFetch: { backends: BackendMeta[]; config: FetchConfig };
        platformServices?: ManagedHint[];
        platformDefaults?: PlatformDefaults;
      }>("/api/capabilities");
      const nextSearch: SearchConfig = {
        defaultEngine: res.webSearch.config.defaultEngine,
        engines: res.webSearch.config.engines ?? {},
      };
      const nextFetch: FetchConfig = {
        defaultBackend: res.webFetch.config.defaultBackend,
        backends: res.webFetch.config.backends ?? {},
      };
      setEngines(res.webSearch.engines);
      setBackends(res.webFetch.backends);
      searchConfigRef.current = nextSearch;
      fetchConfigRef.current = nextFetch;
      setSearchConfig(nextSearch);
      setFetchConfig(nextFetch);
      setManaged(res.platformServices ?? []);
      setPlatformDefaults(res.platformDefaults ?? null);
      setLoaded(true);
    } catch (err) {
      setLoadError(safeConnectionText(err));
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  const searchRows = useMemo((): FlatRow[] => {
    const rows: FlatRow[] = [];
    for (const meta of engines) {
      const cfg = searchConfig.engines[meta.id];
      if (!cfg?.enabled) continue;
      const plat = managedFor(managed, "search-engine", meta.id);
      for (const slot of cfg.slots ?? []) {
        rows.push({
          kind: "search",
          serviceId: meta.id,
          serviceName: slot.usePlatform ? ZAKURA_AUTO_NAME : meta.name,
          slot,
          meta,
          platform: plat,
        });
      }
    }
    return rows;
  }, [engines, searchConfig, managed]);

  const fetchRows = useMemo((): FlatRow[] => {
    const rows: FlatRow[] = [];
    for (const meta of backends) {
      const cfg = fetchConfig.backends[meta.id];
      if (!cfg?.enabled) continue;
      const plat = managedFor(managed, "fetch-backend", meta.id);
      for (const slot of cfg.slots ?? []) {
        rows.push({
          kind: "fetch",
          serviceId: meta.id,
          serviceName: slot.usePlatform ? ZAKURA_AUTO_NAME : meta.name,
          slot,
          meta,
          platform: plat,
        });
      }
    }
    return rows;
  }, [backends, fetchConfig, managed]);

  const searchEnabledIds = useMemo(
    () =>
      Object.entries(searchConfig.engines)
        .filter(([, v]) => v?.enabled)
        .map(([k]) => k),
    [searchConfig],
  );

  const fetchEnabledIds = useMemo(
    () =>
      Object.entries(fetchConfig.backends)
        .filter(([, v]) => v?.enabled)
        .map(([k]) => k),
    [fetchConfig],
  );

  function openPicker(kind: "search" | "fetch") {
    setPickerKind(kind);
    setPickerOpen(true);
  }

  function addSlot(
    kind: "search" | "fetch",
    serviceId: string,
    opts: { usePlatform?: boolean; openEditor?: boolean; label?: string },
  ) {
    const meta =
      kind === "search"
        ? engines.find((e) => e.id === serviceId)
        : backends.find((b) => b.id === serviceId);
    if (!meta) return;

    const slot: SlotPublic = {
      id: newId(),
      label: opts.usePlatform ? opts.label ?? "Zakura 自动" : undefined,
      usePlatform: opts.usePlatform || undefined,
      hasApiKey: false,
      apiKey: "",
      baseUrl: "",
      extra: {},
    };

    if (kind === "search") {
      const curr = searchConfigRef.current;
      const prev = curr.engines[serviceId];
      const slots = [...(prev?.slots ?? []), slot];
      const next: SearchConfig = {
        ...curr,
        engines: {
          ...curr.engines,
          [serviceId]: { enabled: true, slots },
        },
        defaultEngine: curr.defaultEngine ?? serviceId,
      };
      searchConfigRef.current = next;
      setSearchConfig(next);
      saveNow({ search: next });
    } else {
      const curr = fetchConfigRef.current;
      const prev = curr.backends[serviceId];
      const slots = [...(prev?.slots ?? []), slot];
      const next: FetchConfig = {
        ...curr,
        backends: {
          ...curr.backends,
          [serviceId]: { enabled: true, slots },
        },
        defaultBackend: curr.defaultBackend ?? serviceId,
      };
      fetchConfigRef.current = next;
      setFetchConfig(next);
      saveNow({ fetch: next });
    }

    setPickerOpen(false);

    if (opts.openEditor !== false) {
      setEditRow({
        kind,
        serviceId,
        serviceName: opts.usePlatform ? "Zakura 自动" : meta.name,
        slot,
        meta,
        platform: managedFor(
          managed,
          kind === "search" ? "search-engine" : "fetch-backend",
          serviceId,
        ),
      });
    } else {
      toast.success(
        opts.usePlatform ? "已添加 Zakura 自动" : `已添加 ${meta.name}`,
      );
    }
  }

  function removeSlot(kind: "search" | "fetch", serviceId: string, slotId: string) {
    if (kind === "search") {
      const curr = searchConfigRef.current;
      const prev = curr.engines[serviceId];
      if (!prev) return;
      const slots = (prev.slots ?? []).filter((s) => s.id !== slotId);
      const nextEngines = { ...curr.engines };
      if (slots.length === 0) delete nextEngines[serviceId];
      else nextEngines[serviceId] = { enabled: true, slots };
      let defaultEngine = curr.defaultEngine;
      if (defaultEngine === serviceId && !nextEngines[serviceId]) {
        defaultEngine = Object.keys(nextEngines)[0];
      }
      const next: SearchConfig = { ...curr, engines: nextEngines, defaultEngine };
      searchConfigRef.current = next;
      setSearchConfig(next);
      saveNow({ search: next });
    } else {
      const curr = fetchConfigRef.current;
      const prev = curr.backends[serviceId];
      if (!prev) return;
      const slots = (prev.slots ?? []).filter((s) => s.id !== slotId);
      const nextBackends = { ...curr.backends };
      if (slots.length === 0) delete nextBackends[serviceId];
      else nextBackends[serviceId] = { enabled: true, slots };
      let defaultBackend = curr.defaultBackend;
      if (defaultBackend === serviceId && !nextBackends[serviceId]) {
        defaultBackend = Object.keys(nextBackends)[0];
      }
      const next: FetchConfig = { ...curr, backends: nextBackends, defaultBackend };
      fetchConfigRef.current = next;
      setFetchConfig(next);
      saveNow({ fetch: next });
    }
  }

  function patchSlot(
    kind: "search" | "fetch",
    serviceId: string,
    slotId: string,
    patch: Partial<SlotPublic>,
  ) {
    if (kind === "search") {
      const curr = searchConfigRef.current;
      const prev = curr.engines[serviceId];
      if (!prev) return;
      const next: SearchConfig = {
        ...curr,
        engines: {
          ...curr.engines,
          [serviceId]: {
            enabled: true,
            slots: (prev.slots ?? []).map((s) =>
              s.id === slotId ? { ...s, ...patch } : s,
            ),
          },
        },
      };
      searchConfigRef.current = next;
      setSearchConfig(next);
      schedule({ search: next });
    } else {
      const curr = fetchConfigRef.current;
      const prev = curr.backends[serviceId];
      if (!prev) return;
      const next: FetchConfig = {
        ...curr,
        backends: {
          ...curr.backends,
          [serviceId]: {
            enabled: true,
            slots: (prev.slots ?? []).map((s) =>
              s.id === slotId ? { ...s, ...patch } : s,
            ),
          },
        },
      };
      fetchConfigRef.current = next;
      setFetchConfig(next);
      schedule({ fetch: next });
    }
    if (editRow?.slot.id === slotId) {
      setEditRow((r) => (r ? { ...r, slot: { ...r.slot, ...patch } } : r));
    }
  }

  function handleDefaultEngineChange(defaultEngine: string) {
    const next: SearchConfig = { ...searchConfigRef.current, defaultEngine };
    searchConfigRef.current = next;
    setSearchConfig(next);
    saveNow({ search: next });
  }

  function handleDefaultBackendChange(defaultBackend: string) {
    const next: FetchConfig = { ...fetchConfigRef.current, defaultBackend };
    fetchConfigRef.current = next;
    setFetchConfig(next);
    saveNow({ fetch: next });
  }

  function closeEditor() {
    flush();
    setEditRow(null);
  }

  const pickerCatalog = useMemo((): PickerItem[] => {
    const mapKind = pickerKind === "search" ? "search-engine" : "fetch-backend";
    const platformForKind = managed.filter((m) => m.mapsTo.kind === mapKind);
    const items: PickerItem[] = platformForKind.map((platform) => ({
      type: "zakura-auto" as const,
      kind: pickerKind,
      serviceId: platform.mapsTo.id,
      platform,
    }));

    const list =
      pickerKind === "search"
        ? engines.map((meta) => ({ type: "provider" as const, kind: "search" as const, meta }))
        : backends.map((meta) => ({ type: "provider" as const, kind: "fetch" as const, meta }));

    list.sort((a, b) => a.meta.name.localeCompare(b.meta.name, "zh"));
    items.push(...list);
    return items;
  }, [pickerKind, engines, backends, managed]);

  function onPickItem(item: PickerItem) {
    if (item.type === "zakura-auto") {
      addSlot(item.kind, item.serviceId, {
        usePlatform: true,
        openEditor: true,
        label: "Zakura 自动",
      });
      return;
    }
    addSlot(item.kind, item.meta.id, { usePlatform: false, openEditor: true });
  }

  if (loadError) return (
    <div role="alert" className="flex flex-wrap items-center gap-3 text-sm">
      {loadError}
      <Button variant="outline" size="sm" onClick={() => void load()}>重试</Button>
    </div>
  );

  return (
    <div className="space-y-6">
      {loaded && (status !== "idle" || error) && (
        <SettingsSaveIndicator status={status} error={error && safeConnectionText(error)} />
      )}
      {!loaded ? (
        <PageLoading />
      ) : (
        <>
          <ServiceSection
            title="搜索"
            defaultLabel="默认引擎"
            defaultValue={searchConfig.defaultEngine ?? searchEnabledIds[0] ?? ""}
            defaultItems={searchEnabledIds.map((id) => {
              const metaName = engines.find((e) => e.id === id)?.name ?? id;
              return {
                value: id,
                label: serviceDisplayName(
                  metaName,
                  searchConfig.engines[id]?.slots,
                ),
              };
            })}
            onDefaultChange={handleDefaultEngineChange}
            rows={searchRows}
            onAdd={() => openPicker("search")}
            onEdit={setEditRow}
            onRemove={(row) => removeSlot("search", row.serviceId, row.slot.id)}
          />

          <ServiceSection
            title="抓取"
            defaultLabel="默认抓取服务"
            defaultValue={fetchConfig.defaultBackend ?? fetchEnabledIds[0] ?? ""}
            defaultItems={fetchEnabledIds.map((id) => {
              const metaName = backends.find((b) => b.id === id)?.name ?? id;
              return {
                value: id,
                label: serviceDisplayName(
                  metaName,
                  fetchConfig.backends[id]?.slots,
                ),
              };
            })}
            onDefaultChange={handleDefaultBackendChange}
            rows={fetchRows}
            onAdd={() => openPicker("fetch")}
            onEdit={setEditRow}
            onRemove={(row) => removeSlot("fetch", row.serviceId, row.slot.id)}
          />
        </>
      )}

      <Dialog open={pickerOpen} onOpenChange={setPickerOpen}>
        <DialogContent className="overflow-y-auto sm:max-w-sm">
          <DialogHeader>
            <DialogTitle>
              添加{pickerKind === "search" ? "搜索" : "抓取"}提供商
            </DialogTitle>
          </DialogHeader>
          <div className="max-h-[60vh] space-y-1 overflow-y-auto">
            {pickerCatalog.length === 0 && <p className="py-3 text-sm text-muted-foreground">暂无可添加的服务</p>}
            {pickerCatalog.map((item) => {
              if (item.type === "zakura-auto") {
                const multiAuto =
                  pickerCatalog.filter((i) => i.type === "zakura-auto").length > 1;
                return (
                  <button
                    key={`zakura-auto:${item.platform.key}`}
                    type="button"
                    onClick={() => onPickItem(item)}
                    className="flex w-full items-center justify-between rounded-xl gap-3 px-2 py-2.5 text-left transition-colors hover:bg-hover focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring active:bg-active"
                  >
                    <span className="min-w-0">
                      <span className="inline-flex items-center gap-1.5 text-sm font-medium">
                        <Cloud className="size-3.5 shrink-0 text-muted-foreground" />
                        {multiAuto && !multiTenant
                          ? `Zakura 自动 · ${item.platform.name}`
                          : "Zakura 自动"}
                      </span>
                      <span className="block text-xs text-muted-foreground">
                        使用平台托管，无需配置
                      </span>
                    </span>
                  </button>
                );
              }
              return (
                <button
                  key={item.meta.id}
                  type="button"
                  onClick={() => onPickItem(item)}
                  className="flex w-full items-center justify-between rounded-xl gap-2 px-2 py-2.5 text-left transition-colors hover:bg-hover focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring active:bg-active"
                >
                  <span className="min-w-0">
                    <span className="block text-sm font-medium">{item.meta.name}</span>
                    {item.meta.requiresApiKey ? (
                      <span className="block text-xs text-muted-foreground">需 API Key</span>
                    ) : item.meta.requiresBaseUrl ? (
                      <span className="block text-xs text-muted-foreground">需自建端点</span>
                    ) : null}
                  </span>
                </button>
              );
            })}
          </div>
        </DialogContent>
      </Dialog>

      <Dialog
        open={Boolean(editRow)}
        onOpenChange={(o) => {
          if (!o) closeEditor();
        }}
      >
        <DialogContent className="overflow-y-auto sm:max-w-md">
          {editRow ? (
            <>
              <DialogHeader>
                <DialogTitle>
                  {editRow.slot.usePlatform
                    ? "Zakura 自动"
                    : editRow.serviceName}
                  {!editRow.slot.usePlatform && editRow.slot.label
                    ? ` · ${editRow.slot.label}`
                    : ""}
                </DialogTitle>
              </DialogHeader>
              <div className="space-y-3">
                {!editRow.slot.usePlatform && (editRow.meta.apiKeyUrl || editRow.meta.docsUrl) ? (
                  <div className="flex flex-wrap gap-3 text-[12px]">
                    {editRow.meta.apiKeyUrl ? (
                      <a
                        href={editRow.meta.apiKeyUrl}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center gap-1 text-primary hover:underline"
                      >
                        获取 API Key
                        <ExternalLink className="size-3" />
                      </a>
                    ) : null}
                    {editRow.meta.docsUrl ? (
                      <a
                        href={editRow.meta.docsUrl}
                        target="_blank"
                        rel="noreferrer"
                        className="inline-flex items-center gap-1 text-muted-foreground hover:underline"
                      >
                        文档
                        <ExternalLink className="size-3" />
                      </a>
                    ) : null}
                  </div>
                ) : null}

                {editRow.slot.usePlatform ? (
                  <p className="text-sm text-muted-foreground">
                    由平台托管，无需额外配置。
                  </p>
                ) : (
                  <>
                    <div className="space-y-1">
                      <Label htmlFor="web-label">备注（可选）</Label>
                      <Input
                        id="web-label"
                        value={editRow.slot.label ?? ""}
                        placeholder="如：主账号 / 备用"
                        onChange={(e) =>
                          patchSlot(editRow.kind, editRow.serviceId, editRow.slot.id, {
                            label: e.target.value,
                          })
                        }
                      />
                    </div>

                    {(editRow.meta.requiresApiKey ||
                      editRow.slot.hasApiKey ||
                      editRow.slot.apiKey !== undefined) && (
                      <div className="space-y-1">
                        <div className="flex items-center justify-between">
                          <Label htmlFor="web-key">API Key</Label>
                        </div>
                        <Input
                          type="password"
                          autoComplete="off"
                          id="web-key"
                          value={editRow.slot.apiKey ?? ""}
                          placeholder={
                            editRow.slot.hasApiKey ? "•••• 留空不改" : "必填"
                          }
                          onChange={(e) =>
                            patchSlot(
                              editRow.kind,
                              editRow.serviceId,
                              editRow.slot.id,
                              { apiKey: e.target.value },
                            )
                          }
                        />
                      </div>
                    )}

                    {editRow.meta.requiresBaseUrl ||
                    editRow.serviceId === "searxng" ||
                    editRow.serviceId === "sogou" ||
                    editRow.serviceId === "yandex" ||
                    editRow.serviceId === "firecrawl" ||
                    editRow.serviceId === "crawl4ai" ||
                    editRow.serviceId === "jina-reader" ||
                    editRow.serviceId === "cloudflare-markdown" ? (
                      <div className="space-y-1">
                        <Label htmlFor="web-url">Base URL</Label>
                        <Input
                          className="font-mono text-sm"
                          id="web-url"
                          autoComplete="off"
                          type={safeConnectionText(editRow.slot.baseUrl ?? "") === (editRow.slot.baseUrl ?? "") ? "text" : "password"}
                          value={editRow.slot.baseUrl ?? ""}
                          placeholder={
                            editRow.serviceId === "jina-reader"
                              ? "默认 https://r.jina.ai"
                              : editRow.serviceId === "cloudflare-markdown"
                                ? "默认 https://markdown.new"
                                : "https://..."
                          }
                          onChange={(e) =>
                            patchSlot(
                              editRow.kind,
                              editRow.serviceId,
                              editRow.slot.id,
                              { baseUrl: e.target.value },
                            )
                          }
                        />
                      </div>
                    ) : null}

                    {editRow.kind === "search" &&
                      ((editRow.meta as EngineMeta).extraFields ?? []).map((f) => (
                        <div key={f.key} className="space-y-1">
                          <Label className="text-xs">{f.title}</Label>
                          <Input
                            aria-label={f.title}
                            type={f.secret ? "password" : "text"}
                            value={editRow.slot.extra?.[f.key] ?? ""}
                            placeholder={f.placeholder}
                            onChange={(e) =>
                              patchSlot(
                                editRow.kind,
                                editRow.serviceId,
                                editRow.slot.id,
                                {
                                  extra: {
                                    ...(editRow.slot.extra ?? {}),
                                    [f.key]: e.target.value,
                                  },
                                },
                              )
                            }
                          />
                        </div>
                      ))}
                  </>
                )}

                <div className="flex justify-end gap-2 pt-1">
                  <Button size="sm" variant="outline" onClick={closeEditor}>
                    完成
                  </Button>
                </div>
              </div>
            </>
          ) : null}
        </DialogContent>
      </Dialog>
    </div>
  );
}

function ServiceSection({
  title,
  defaultLabel,
  defaultValue,
  defaultItems,
  onDefaultChange,
  rows,
  onAdd,
  onEdit,
  onRemove,
}: {
  title: string;
  defaultLabel: string;
  defaultValue: string;
  defaultItems: { value: string; label: string }[];
  onDefaultChange: (v: string) => void;
  rows: FlatRow[];
  onAdd: () => void;
  onEdit: (row: FlatRow) => void;
  onRemove: (row: FlatRow) => void;
}) {
  const { confirm } = useConfirmDialog();
  const counts = useMemo(() => {
    const m = new Map<string, number>();
    for (const r of rows) {
      m.set(r.serviceId, (m.get(r.serviceId) ?? 0) + 1);
    }
    return m;
  }, [rows]);

  return (
    <Card className="gap-4 px-5">
      <div className="flex items-center justify-between gap-3">
        <h2 className="text-base font-medium">{title}</h2>
        <Button size="sm" variant="outline" aria-label={`添加${title}服务`} onClick={onAdd}>
          <Plus />添加
        </Button>
      </div>
      {defaultItems.length > 1 ? (
        <div className="mb-3 max-w-xs space-y-2">
          <Label className="text-xs">{defaultLabel}</Label>
          <Select
            value={defaultValue}
            onValueChange={(v) => {
              if (v != null) onDefaultChange(v);
            }}
            items={defaultItems}
          >
            <SelectTrigger aria-label={defaultLabel} className="w-full">
              <SelectValue placeholder="选择默认">
                {(value) => {
                  const v = Array.isArray(value) ? value[0] : value;
                  if (v == null || v === "") return null;
                  return (
                    defaultItems.find((it) => it.value === v)?.label ?? "请选择"
                  );
                }}
              </SelectValue>
            </SelectTrigger>
            <SelectContent>
              {defaultItems.map((it) => (
                <SelectItem key={it.value} value={it.value} label={it.label}>
                  {it.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
      ) : null}

      {rows.length === 0 ? (
        <p className="text-sm text-muted-foreground">尚未添加{title}服务</p>
      ) : (
        <ul className="space-y-1">
          {rows.map((row) => {
            const label = row.slot.label?.trim();
            const name = label && label !== row.serviceName ? `${row.serviceName} · ${label}` : row.serviceName;
            const needsKey = !row.slot.usePlatform && row.meta.requiresApiKey && !row.slot.hasApiKey && !row.slot.apiKey?.trim();
            const needsUrl = !row.slot.usePlatform && row.meta.requiresBaseUrl && !row.slot.baseUrl?.trim();
            const detail = [needsKey && "请填写 API Key", needsUrl && "请填写服务地址", (counts.get(row.serviceId) ?? 0) > 1 && "轮询"].filter(Boolean).join(" · ");
            return (
              <li key={`${row.serviceId}:${row.slot.id}`} className="-mx-2 flex items-center gap-3 rounded-xl p-2 transition-colors hover:bg-hover">
                <button type="button" onClick={() => onEdit(row)} className="min-w-0 flex-1 py-1 text-left text-sm hover:underline">
                  {name}
                  {detail && <span className="mt-1 block text-[13px] text-muted-foreground">{detail}</span>}
                </button>
                <Button variant="ghost" size="icon" aria-label={`删除 ${name}`} onClick={async () => {
                  if (await confirm({ title: `删除「${name}」？`, description: `此${title}配置将从团队中移除。`, confirmLabel: "删除" })) onRemove(row);
                }}>
                  <Trash2 />
                </Button>
              </li>
            );
          })}
        </ul>
      )}
    </Card>
  );
}
