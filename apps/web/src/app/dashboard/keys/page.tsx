"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import { Plus, Trash2 } from "lucide-react";
import { api } from "@/lib/api";
import { fetchSpaces, type SpaceItem } from "@/lib/spaces";
import { EmptyState, PageHeader, PageShell, SettingsLoadError, TableActions, tableGroupClass } from "@/components/settings-shell";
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
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputCopy } from "@/components/ui/input-copy";
import { PageLoading } from "@/components/ui/progress-linear";
import { SearchField } from "@/components/ui/search-field";
import { Table, TableBody, TableCell, TableEmpty, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tooltip } from "@/components/ui/tooltip";
import { useFuzzySearch } from "@/hooks/use-fuzzy-search";
import { usePermissions } from "@/hooks/use-permissions";
import { errorText, permissionNeededText } from "@/lib/permissions";

type KeyRow = {
  id: string;
  name: string;
  keyPrefix: string;
  spaceId?: string | null;
  scopes?: string[];
  lastUsedAt?: string | null;
  createdAt: string;
};

const tableBox =
  tableGroupClass;

const errMessage = errorText;

export default function KeysPage() {
  const { confirm } = useConfirmDialog();
  const { can, isTeamAdmin } = usePermissions();
  const canManage = can("apikeys.manage");
  const [rows, setRows] = useState<KeyRow[]>([]);
  const [spaces, setSpaces] = useState<SpaceItem[]>([]);
  const [loadError, setLoadError] = useState("");
  const [loading, setLoading] = useState(true);
  const [open, setOpen] = useState(false);
  const [deletingId, setDeletingId] = useState<string | null>(null);
  const [q, setQ] = useState("");
  const filtered = useFuzzySearch(rows, q, { keys: ["name", "keyPrefix"] });

  const spaceNameById = useMemo(
    () => new Map(spaces.map((s) => [s.id, s.name])),
    [spaces],
  );

  const load = useCallback(async () => {
    try {
      const [keysRes, spacesRes] = await Promise.all([
        api<KeyRow[]>("/api/api-keys"),
        fetchSpaces().catch(() => [] as SpaceItem[]),
      ]);
      setLoadError("");
      setRows(keysRes);
      setSpaces(spacesRes);
    } catch (err) {
      setLoadError(errMessage(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  async function revokeKey(row: KeyRow) {
    if (
      !(await confirm({
        title: `撤销密钥「${row.name}」？`,
        description: "撤销后使用该密钥的客户端与脚本将立即失去访问权限。",
        confirmLabel: "撤销",
      }))
    ) {
      return;
    }
    setDeletingId(row.id);
    try {
      await api(`/api/api-keys/${encodeURIComponent(row.id)}`, {
        method: "DELETE",
      });
      setRows((prev) => prev.filter((item) => item.id !== row.id));
    } catch (err) {
      toast.error(errMessage(err));
    } finally {
      setDeletingId(null);
    }
  }

  function scopeLabel(row: KeyRow) {
    const spaceId = row.spaceId?.trim() || "";
    const scopes = (row.scopes ?? []).filter(Boolean);
    const customScopes =
      scopes.length > 0 && !scopes.includes("*") ? scopes.join(", ") : null;

    if (spaceId) {
      return (
        <>
          <span className="block">Space：{spaceNameById.get(spaceId) ?? "名称不可用"}</span>
          {customScopes ? <code className="block font-mono text-caption">{customScopes}</code> : null}
        </>
      );
    }
    if (customScopes) return <code className="font-mono text-caption">{customScopes}</code>;
    return "整个团队";
  }

  const createButton = (
    <Button leadingIcon={Plus} onClick={() => setOpen(true)}>
      创建密钥
    </Button>
  );

  return (
    <PageShell>
      <PageHeader
        title="API 密钥"
        description={
          !canManage
            ? permissionNeededText("apikeys.manage")
            : isTeamAdmin
              ? "团队所有成员的 API 密钥。脚本和客户端用它访问团队的 API。"
              : "你的 API 密钥。脚本和客户端用它以你的身份访问团队的 API。"
        }
        actions={canManage ? createButton : null}
      />

      {loading ? (
        <PageLoading />
      ) : loadError ? (
        <SettingsLoadError label="API 密钥" error={loadError} onRetry={() => void load()} />
      ) : !rows.length ? (
        <div className="rounded-xl border border-border bg-card">
          <EmptyState
            title={isTeamAdmin ? "团队还没有 API 密钥" : "你还没有 API 密钥"}
            description={canManage ? "创建一个密钥，在脚本或命令行里用它调用团队的 API。" : undefined}
            action={
              canManage ? (
                <Button variant="secondary" size="compact" leadingIcon={Plus} onClick={() => setOpen(true)}>
                  创建密钥
                </Button>
              ) : undefined
            }
          />
        </div>
      ) : (
        <div className="flex flex-col gap-3">
          {rows.length > 8 ? (
            <SearchField
              size="compact"
              value={q}
              onValueChange={setQ}
              placeholder="搜索密钥"
              className="w-64"
            />
          ) : null}
          <div className={tableBox}>
            <Table size="compact">
              <TableHeader>
                <TableRow>
                  <TableHead>名称</TableHead>
                  <TableHead>范围</TableHead>
                  <TableHead className="w-44">最近使用</TableHead>
                  <TableHead className="w-44">创建时间</TableHead>
                  <TableHead className="w-12"><span className="sr-only">操作</span></TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {filtered.map((r, index) => (
                  <TableRow key={r.id} index={index}>
                    <TableCell>
                      <span className="block font-medium text-foreground">{r.name}</span>
                      <code className="block font-mono text-caption">{r.keyPrefix}…</code>
                    </TableCell>
                    <TableCell>{scopeLabel(r)}</TableCell>
                    <TableCell className="tabular-nums">
                      {r.lastUsedAt ? new Date(r.lastUsedAt).toLocaleString() : "从未使用"}
                    </TableCell>
                    <TableCell className="tabular-nums">{new Date(r.createdAt).toLocaleString()}</TableCell>
                    <TableCell>
                      {canManage ? (
                        <TableActions>
                          <Tooltip content="撤销">
                            <Button
                              size="icon-compact"
                              variant="ghost"
                              loading={deletingId === r.id}
                              aria-label={`撤销 ${r.name}`}
                              onClick={() => void revokeKey(r)}
                            >
                              <Trash2 />
                            </Button>
                          </Tooltip>
                        </TableActions>
                      ) : null}
                    </TableCell>
                  </TableRow>
                ))}
                {!filtered.length ? <TableEmpty columns={5} rows={2} title={`没有匹配「${q}」的密钥`} /> : null}
              </TableBody>
            </Table>
          </div>
        </div>
      )}

      <CreateKeyDialog open={open} onOpenChange={setOpen} onCreated={load} />
    </PageShell>
  );
}

function CreateKeyDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: () => Promise<void>;
}) {
  const [name, setName] = useState("");
  const [created, setCreated] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (open) {
      setName("");
      setCreated(null);
      setBusy(false);
      setError(null);
    }
  }, [open]);

  async function submit() {
    if (busy) return;
    setBusy(true);
    setError(null);
    try {
      const res = await api<{ rawKey: string }>("/api/api-keys", {
        method: "POST",
        json: { name: name.trim() || "api-key" },
      });
      setCreated(res.rawKey);
      await onCreated();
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
            if (created) onOpenChange(false);
            else void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle>创建 API 密钥</DialogTitle>
            <DialogDescription>
              {created
                ? "密钥只显示这一次，关闭后无法再查看。现在复制并保存好。"
                : "起一个能认出用途的名字，比如脚本或机器的名字。"}
            </DialogDescription>
          </DialogHeader>
          {created ? (
            <InputCopy label="密钥" value={created} />
          ) : (
            <Field>
              <FieldLabel htmlFor="key-name">名称</FieldLabel>
              <Input
                id="key-name"
                autoFocus
                value={name}
                placeholder="例如 cli-script"
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
          )}
          {error ? <p role="alert" className="mt-3 text-body text-destructive">{error}</p> : null}
          <DialogFooter>
            {created ? (
              <Button type="submit">完成</Button>
            ) : (
              <>
                <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
                  取消
                </Button>
                <Button type="submit" loading={busy}>
                  创建密钥
                </Button>
              </>
            )}
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
