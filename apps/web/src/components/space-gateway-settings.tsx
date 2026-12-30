"use client";

import { useEffect, useRef, useState } from "react";
import { Plus, Trash2 } from "lucide-react";
import { safeConnectionText } from "@/lib/connection-text";
import { api } from "@/lib/api";
import type { SaveStatus } from "@/hooks/use-auto-save";
import {
  SettingsRow,
  SettingsSaveIndicator,
  SettingsSection,
} from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { PageLoading } from "@/components/ui/progress-linear";
import { Textarea } from "@/components/ui/textarea";
import { Tooltip } from "@/components/ui/tooltip";

type ModelMapRow = { id: string; from: string; to: string };
type GatewayConfig = {
  cloud: {
    gatewayModelMap?: Record<string, string>;
    gatewayRequestDefaults?: Record<string, Record<string, unknown>>;
  };
};

export function SpaceGatewaySettings({ spaceId }: { spaceId: string }) {
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [mapRows, setMapRows] = useState<ModelMapRow[]>([]);
  const mapRowsRef = useRef(mapRows);
  mapRowsRef.current = mapRows;
  const [savingMap, setSavingMap] = useState(false);
  const [saveStatus, setSaveStatus] = useState<SaveStatus>("idle");
  const [saveError, setSaveError] = useState<string | null>(null);
  const savedTimerRef = useRef<number | null>(null);
  const [defaults, setDefaults] = useState("");
  const [defaultsDraft, setDefaultsDraft] = useState("");
  const [defaultsOpen, setDefaultsOpen] = useState(false);
  const [savingDefaults, setSavingDefaults] = useState(false);
  const [defaultsError, setDefaultsError] = useState("");

  useEffect(() => {
    return () => {
      if (savedTimerRef.current !== null) {
        window.clearTimeout(savedTimerRef.current);
      }
    };
  }, []);

  function markSaving() {
    if (savedTimerRef.current !== null) {
      window.clearTimeout(savedTimerRef.current);
      savedTimerRef.current = null;
    }
    setSaveError(null);
    setSaveStatus("saving");
  }

  function markSaved() {
    setSaveError(null);
    setSaveStatus("saved");
    if (savedTimerRef.current !== null) {
      window.clearTimeout(savedTimerRef.current);
    }
    savedTimerRef.current = window.setTimeout(() => {
      setSaveStatus("idle");
      savedTimerRef.current = null;
    }, 2400);
  }

  function markSaveError(err: unknown) {
    const message = safeConnectionText(err);
    setSaveError(message);
    setSaveStatus("error");
  }

  useEffect(() => {
    let cancelled = false;
    void api<GatewayConfig>(`/api/spaces/${spaceId}/gateway/config`)
      .then((config) => {
        if (cancelled) return;
        const formattedDefaults = config.cloud.gatewayRequestDefaults
          ? JSON.stringify(config.cloud.gatewayRequestDefaults, null, 2)
          : "";
        setDefaults(formattedDefaults);
        setDefaultsDraft(formattedDefaults);
        setMapRows(
          Object.entries(config.cloud.gatewayModelMap ?? {}).map(
            ([from, to], i) => ({
              id: `${i}-${from}`,
              from,
              to,
            }),
          ),
        );
      })
      .catch((err) => {
        if (!cancelled) {
          setError(safeConnectionText(err));
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [spaceId]);

  async function saveMap(rows: ModelMapRow[]) {
    const gatewayModelMap: Record<string, string> = {};
    for (const row of rows) {
      if (row.from.trim() && row.to.trim()) {
        gatewayModelMap[row.from.trim()] = row.to.trim();
      }
    }
    setSavingMap(true);
    markSaving();
    try {
      await api(`/api/spaces/${spaceId}/gateway/config`, {
        method: "PUT",
        json: {
          gatewayModelMap: Object.keys(gatewayModelMap).length
            ? gatewayModelMap
            : null,
        },
      });
      markSaved();
    } catch (err) {
      markSaveError(err);
    } finally {
      setSavingMap(false);
    }
  }

  function updateRow(
    id: string,
    patch: Partial<Pick<ModelMapRow, "from" | "to">>,
  ) {
    setSaveStatus("dirty");
    setMapRows((rows) =>
      rows.map((row) => (row.id === id ? { ...row, ...patch } : row)),
    );
  }

  async function saveDefaults() {
    let value: unknown;
    try {
      const trimmed = defaultsDraft.trim();
      value = trimmed ? JSON.parse(trimmed) : null;
    } catch {
      setDefaultsError("不是有效的 JSON。");
      return;
    }
    setSavingDefaults(true);
    setDefaultsError("");
    markSaving();
    try {
      await api(`/api/spaces/${spaceId}/gateway/config`, {
        method: "PUT",
        json: { gatewayRequestDefaults: value },
      });
      const normalized = value ? JSON.stringify(value, null, 2) : "";
      setDefaults(normalized);
      setDefaultsDraft(normalized);
      setDefaultsOpen(false);
      markSaved();
    } catch (err) {
      markSaveError(err);
      setDefaultsError(safeConnectionText(err));
    } finally {
      setSavingDefaults(false);
    }
  }

  if (loading) return <PageLoading rows={2} />;
  if (error) {
    return (
      <p role="alert" className="text-body text-destructive">
        网关设置加载失败：{error}
      </p>
    );
  }

  const configuredDefaults = defaults.trim()
    ? Object.keys(JSON.parse(defaults) as Record<string, unknown>).join("、")
    : "";

  return (
    <>
      <SettingsSection
        title="网关模型"
        description="只影响通过 AI Gateway 发来的请求。"
        action={<SettingsSaveIndicator status={saveStatus} error={saveError} />}
      >
        <SettingsRow
          label="请求默认参数"
          description={configuredDefaults ? `已为 ${configuredDefaults} 设置默认参数。` : "按协议补充客户端未传入的参数。"}
        >
          <Button
            type="button"
            size="compact"
            variant="secondary"
            onClick={() => {
              setDefaultsDraft(defaults);
              setDefaultsError("");
              setDefaultsOpen(true);
            }}
          >
            编辑
          </Button>
        </SettingsRow>

        <SettingsRow label="模型名转发" description="把客户端请求的模型名换成实际模型。未匹配时使用原名。">
          <Button
            type="button"
            size="compact"
            variant="secondary"
            leadingIcon={Plus}
            disabled={savingMap}
            onClick={() => {
              setMapRows((rows) => [
                ...rows,
                { id: crypto.randomUUID(), from: "", to: "" },
              ]);
            }}
          >
            添加转发
          </Button>
        </SettingsRow>
        {mapRows.map((row) => (
          <div key={row.id} className="flex items-center gap-2">
            <Input
              aria-label="客户端模型名"
              value={row.from}
              placeholder="客户端模型名"
              className="min-w-0 flex-1 font-mono"
              onChange={(event) =>
                updateRow(row.id, { from: event.target.value })
              }
              onBlur={() => void saveMap(mapRowsRef.current)}
            />
            <span aria-hidden="true" className="shrink-0 text-caption text-muted-foreground">
              转为
            </span>
            <Input
              aria-label="实际模型名"
              value={row.to}
              placeholder="实际模型名"
              className="min-w-0 flex-1 font-mono"
              onChange={(event) =>
                updateRow(row.id, { to: event.target.value })
              }
              onBlur={() => void saveMap(mapRowsRef.current)}
            />
            <Tooltip content="删除转发">
              <Button
                type="button"
                size="icon-compact"
                variant="ghost"
                disabled={savingMap}
                aria-label="删除转发"
                onClick={() => {
                  const next = mapRowsRef.current.filter(
                    (item) => item.id !== row.id,
                  );
                  setMapRows(next);
                  void saveMap(next);
                }}
              >
                <Trash2 />
              </Button>
            </Tooltip>
          </div>
        ))}
      </SettingsSection>

      <Dialog
        open={defaultsOpen}
        onOpenChange={(open) => {
          if (!savingDefaults) setDefaultsOpen(open);
        }}
      >
        <DialogContent size="lg">
          <DialogHeader>
            <DialogTitle>请求默认参数</DialogTitle>
            <DialogDescription>
              按 chat、responses、messages 分别设置 JSON 默认参数。客户端显式传入的参数优先；留空保存可清除默认值。
            </DialogDescription>
          </DialogHeader>
          <Textarea
            aria-label="请求默认参数 JSON"
            rows={7}
            className="font-mono"
            value={defaultsDraft}
            aria-invalid={Boolean(defaultsError) || undefined}
            onChange={(event) => setDefaultsDraft(event.target.value)}
            placeholder={
              '{\n  "chat": { "response_format": { "type": "json_object" } },\n  "responses": { "text": { "format": { "type": "json_object" } } }\n}'
            }
          />
          {defaultsError ? <p role="alert" className="mt-2 text-caption text-destructive">{defaultsError}</p> : null}
          <DialogFooter>
            <Button
              type="button"
              variant="secondary"
              disabled={savingDefaults}
              onClick={() => setDefaultsOpen(false)}
            >
              取消
            </Button>
            <Button
              type="button"
              loading={savingDefaults}
              onClick={() => void saveDefaults()}
            >
              保存
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  );
}
