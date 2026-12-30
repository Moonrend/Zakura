"use client";

import { safeConnectionText } from "@/lib/connection-text";

import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { MoreHorizontal, Plus } from "lucide-react";
import { api } from "@/lib/api";
import { useAutoSave } from "@/hooks/use-auto-save";
import {
  EmptyState,
  ListGroup,
  ListRow,
  SettingsLoadError,
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
} from "@/components/settings-shell";
import { AdvancedFields } from "@/components/admin/advanced-fields";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Field, FieldLabel } from "@/components/ui/field";
import { DropdownContent, DropdownMenu, DropdownTrigger } from "@/components/ui/dropdown";
import { MenuItem } from "@/components/ui/menu-item";
import { Tooltip } from "@/components/ui/tooltip";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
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

/** Services whose endpoint can be overridden even though they don't require one. */
const OPTIONAL_BASE_URL = new Set([
  "searxng",
  "sogou",
  "yandex",
  "firecrawl",
  "crawl4ai",
  "jina-reader",
  "cloudflare-markdown",
]);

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
  // The editor opened right after picking a provider keeps the 添加 title.
  const [addingFromPicker, setAddingFromPicker] = useState(false);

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
    setAddingFromPicker(false);
    setPickerOpen(true);
  }

  function openEditor(row: FlatRow) {
    setAddingFromPicker(false);
    setEditRow(row);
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

  function closeDialog() {
    if (editRow) closeEditor();
    setPickerOpen(false);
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
    setAddingFromPicker(true);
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

  const kindLabel = (kind: "search" | "fetch") => (kind === "search" ? "搜索" : "抓取");
  const dialogKind = editRow?.kind ?? pickerKind;
  const indicator = <SettingsSaveIndicator status={status} error={error && safeConnectionText(error)} />;

  if (loadError) {
    return <SettingsLoadError label="网页检索" error={loadError} onRetry={() => void load()} />;
  }

  if (!loaded) {
    return (
      <div className="flex flex-col gap-8" aria-label="正在加载网页检索">
        {["搜索引擎", "网页抓取"].map((title) => (
          <SettingsSection key={title} title={title} plain>
            <div className="flex flex-col gap-0.5 rounded-xl border border-border bg-card p-1">
              {[0, 1].map((i) => (
                <div key={i} className="flex min-h-11 items-center gap-3 px-3 py-2">
                  <div className="h-4 w-36 rounded-[4px] bg-hover" />
                  <div className="ml-auto h-3 w-16 rounded-[4px] bg-hover" />
                </div>
              ))}
            </div>
          </SettingsSection>
        ))}
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-8">
      <ServiceSection
        title="搜索引擎"
        description="Agent 搜索网页时使用。同一引擎添加多个账号会轮流使用。"
        status={indicator}
        defaultLabel="默认引擎"
        defaultDescription="Agent 搜索时先用它。"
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
        addLabel="添加搜索服务"
        onAdd={() => openPicker("search")}
        onEdit={openEditor}
        onRemove={(row) => removeSlot("search", row.serviceId, row.slot.id)}
      />

      <ServiceSection
        title="网页抓取"
        description="Agent 打开链接、读取网页正文时使用。"
        defaultLabel="默认抓取服务"
        defaultDescription="Agent 读取网页时先用它。"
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
        addLabel="添加抓取服务"
        onAdd={() => openPicker("fetch")}
        onEdit={openEditor}
        onRemove={(row) => removeSlot("fetch", row.serviceId, row.slot.id)}
      />

      {/* One dialog: pick a provider, then its settings replace the list in place. */}
      <Dialog
        open={pickerOpen || Boolean(editRow)}
        onOpenChange={(o) => {
          if (!o) closeDialog();
        }}
      >
        <DialogContent size="sm" className="max-h-[90dvh] overflow-y-auto overscroll-contain">
          {editRow ? (
            <>
              <DialogHeader>
                <DialogTitle className="pr-7">
                  {addingFromPicker
                    ? `添加${kindLabel(dialogKind)}服务`
                    : editRow.slot.usePlatform
                      ? ZAKURA_AUTO_NAME
                      : editRow.serviceName}
                </DialogTitle>
                {addingFromPicker || (!editRow.slot.usePlatform && editRow.slot.label) ? (
                  <DialogDescription>
                    {addingFromPicker
                      ? editRow.slot.usePlatform ? ZAKURA_AUTO_NAME : editRow.serviceName
                      : editRow.slot.label}
                  </DialogDescription>
                ) : null}
              </DialogHeader>
              <SlotEditor
                row={editRow}
                onPatch={(patch) => patchSlot(editRow.kind, editRow.serviceId, editRow.slot.id, patch)}
              />
              <DialogFooter className="items-center">
                <div className="mr-auto min-w-0">{indicator}</div>
                <Button variant="primary" onClick={closeEditor}>
                  完成
                </Button>
              </DialogFooter>
            </>
          ) : (
            <>
              <DialogHeader>
                <DialogTitle className="pr-7">添加{kindLabel(pickerKind)}服务</DialogTitle>
                <DialogDescription>选择一个服务，下一步填写它需要的信息。</DialogDescription>
              </DialogHeader>
              {pickerCatalog.length === 0 ? (
                <p className="text-body text-muted-foreground">暂无可添加的服务。</p>
              ) : (
                <ListGroup aria-label="可添加的服务" className="-mx-1 border-0 bg-transparent p-0">
                  {pickerCatalog.map((item) => {
                    if (item.type === "zakura-auto") {
                      const multiAuto =
                        pickerCatalog.filter((i) => i.type === "zakura-auto").length > 1;
                      return (
                        <ListRow
                          key={`zakura-auto:${item.platform.key}`}
                          title={multiAuto && !multiTenant
                            ? `${ZAKURA_AUTO_NAME}（${item.platform.name}）`
                            : ZAKURA_AUTO_NAME}
                          description="平台托管，无需配置"
                          onClick={() => onPickItem(item)}
                        />
                      );
                    }
                    return (
                      <ListRow
                        key={item.meta.id}
                        title={item.meta.name}
                        description={
                          item.meta.requiresApiKey
                            ? "需要 API Key"
                            : item.meta.requiresBaseUrl
                              ? "需要自建服务地址"
                              : item.meta.description || undefined
                        }
                        onClick={() => onPickItem(item)}
                      />
                    );
                  })}
                </ListGroup>
              )}
              <DialogFooter>
                <Button variant="secondary" onClick={() => setPickerOpen(false)}>
                  取消
                </Button>
              </DialogFooter>
            </>
          )}
        </DialogContent>
      </Dialog>
    </div>
  );
}

function SlotEditor({
  row,
  onPatch,
}: {
  row: FlatRow;
  onPatch: (patch: Partial<SlotPublic>) => void;
}) {
  const { slot, meta, serviceId, kind } = row;

  if (slot.usePlatform) {
    return <p className="text-body text-muted-foreground">由平台托管，无需额外配置。</p>;
  }

  const showKey = meta.requiresApiKey || slot.hasApiKey || slot.apiKey !== undefined;
  const showUrl = meta.requiresBaseUrl || OPTIONAL_BASE_URL.has(serviceId);
  const extraFields = kind === "search" ? (meta as EngineMeta).extraFields ?? [] : [];

  const keyField = (
    <Field>
      <FieldLabel htmlFor="web-key">API Key</FieldLabel>
      <Input
        type="password"
        autoComplete="off"
        id="web-key"
        value={slot.apiKey ?? ""}
        placeholder={slot.hasApiKey ? "•••• 留空不改" : meta.requiresApiKey ? "必填" : "可选"}
        onChange={(e) => onPatch({ apiKey: e.target.value })}
      />
    </Field>
  );
  const urlField = (
    <Field>
      <FieldLabel htmlFor="web-url">Base URL</FieldLabel>
      <Input
        className="font-mono"
        id="web-url"
        autoComplete="off"
        type={safeConnectionText(slot.baseUrl ?? "") === (slot.baseUrl ?? "") ? "text" : "password"}
        value={slot.baseUrl ?? ""}
        placeholder={
          serviceId === "jina-reader"
            ? "默认 https://r.jina.ai"
            : serviceId === "cloudflare-markdown"
              ? "默认 https://markdown.new"
              : "https://..."
        }
        onChange={(e) => onPatch({ baseUrl: e.target.value })}
      />
    </Field>
  );

  const links: ReactNode[] = [];
  if (meta.apiKeyUrl) {
    links.push(
      <a key="key" href={meta.apiKeyUrl} target="_blank" rel="noreferrer" className="underline underline-offset-4 hover:text-foreground">
        获取 API Key
      </a>,
    );
  }
  if (meta.docsUrl) {
    links.push(
      <a key="docs" href={meta.docsUrl} target="_blank" rel="noreferrer" className="underline underline-offset-4 hover:text-foreground">
        文档
      </a>,
    );
  }

  return (
    <div className="flex flex-col gap-4">
      {meta.requiresApiKey && showKey ? keyField : null}
      {meta.requiresBaseUrl ? urlField : null}
      {extraFields.map((f) => (
        <Field key={f.key}>
          <FieldLabel htmlFor={`web-extra-${f.key}`}>{f.title}</FieldLabel>
          <Input
            id={`web-extra-${f.key}`}
            type={f.secret ? "password" : "text"}
            autoComplete="off"
            value={slot.extra?.[f.key] ?? ""}
            placeholder={f.placeholder}
            onChange={(e) =>
              onPatch({
                extra: {
                  ...(slot.extra ?? {}),
                  [f.key]: e.target.value,
                },
              })
            }
          />
        </Field>
      ))}
      {links.length ? (
        <p className="flex flex-wrap gap-3 text-caption text-muted-foreground">{links}</p>
      ) : null}
      <AdvancedFields>
        <Field>
          <FieldLabel htmlFor="web-label">备注</FieldLabel>
          <Input
            id="web-label"
            value={slot.label ?? ""}
            placeholder="如：主账号、备用"
            onChange={(e) => onPatch({ label: e.target.value })}
          />
        </Field>
        {!meta.requiresApiKey && showKey ? keyField : null}
        {!meta.requiresBaseUrl && showUrl ? urlField : null}
      </AdvancedFields>
    </div>
  );
}

function ServiceSection({
  title,
  description,
  status,
  defaultLabel,
  defaultDescription,
  defaultValue,
  defaultItems,
  onDefaultChange,
  rows,
  addLabel,
  onAdd,
  onEdit,
  onRemove,
}: {
  title: string;
  description: string;
  status?: ReactNode;
  defaultLabel: string;
  defaultDescription: string;
  defaultValue: string;
  defaultItems: { value: string; label: string }[];
  onDefaultChange: (v: string) => void;
  rows: FlatRow[];
  addLabel: string;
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

  const addButton = (
    <Button variant="secondary" size="compact" leadingIcon={Plus} aria-label={addLabel} onClick={onAdd}>
      添加
    </Button>
  );

  async function confirmRemove(row: FlatRow, name: string) {
    if (await confirm({ title: `删除「${name}」？`, description: `此${title}配置将从团队中移除。`, confirmLabel: "删除" })) {
      onRemove(row);
    }
  }

  return (
    <SettingsSection
      title={title}
      description={description}
      action={<>{status}{rows.length > 0 ? addButton : null}</>}
      plain
    >
      <div className="flex flex-col gap-3">
        {rows.length === 0 ? (
          <div className="rounded-xl border border-border bg-card">
            <EmptyState title={`还没有${title}服务`} action={addButton} />
          </div>
        ) : (
          <ListGroup aria-label={title}>
            {rows.map((row) => {
              const label = row.slot.label?.trim();
              const name = label && label !== row.serviceName ? `${row.serviceName}（${label}）` : row.serviceName;
              const needsKey = !row.slot.usePlatform && row.meta.requiresApiKey && !row.slot.hasApiKey && !row.slot.apiKey?.trim();
              const needsUrl = !row.slot.usePlatform && row.meta.requiresBaseUrl && !row.slot.baseUrl?.trim();
              const detail = [needsKey && "缺少 API Key", needsUrl && "缺少服务地址", (counts.get(row.serviceId) ?? 0) > 1 && "轮询"].filter(Boolean).join("，");
              return (
                <ListRow
                  key={`${row.serviceId}:${row.slot.id}`}
                  title={row.serviceName}
                  description={label && label !== row.serviceName ? label : undefined}
                  meta={detail || null}
                  aria-haspopup="dialog"
                  onClick={() => onEdit(row)}
                  actions={
                    <DropdownMenu size="compact">
                      <Tooltip content="更多操作">
                        <DropdownTrigger
                          render={
                            <Button variant="ghost" size="icon-compact" aria-label={`更多操作，${name}`}>
                              <MoreHorizontal />
                            </Button>
                          }
                        />
                      </Tooltip>
                      <DropdownContent align="end">
                        <MenuItem index={0} label="编辑" onSelect={() => onEdit(row)} />
                        <MenuItem index={1} label="删除" destructive onSelect={() => void confirmRemove(row, name)} />
                      </DropdownContent>
                    </DropdownMenu>
                  }
                />
              );
            })}
          </ListGroup>
        )}

        {defaultItems.length > 1 ? (
          <div className="rounded-xl border border-border bg-card px-4">
            <SettingsRow label={defaultLabel} description={defaultDescription}>
              <Select value={defaultValue} onValueChange={onDefaultChange}>
                <SelectTrigger aria-label={defaultLabel} placeholder="选择默认" className="w-56" />
                <SelectContent>
                  {defaultItems.map((it, i) => (
                    <SelectItem key={it.value} index={i} value={it.value}>
                      {it.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </SettingsRow>
          </div>
        ) : null}
      </div>
    </SettingsSection>
  );
}
