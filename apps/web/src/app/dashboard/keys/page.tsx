"use client";

import { SettingsDialogContent } from "@/components/settings-dialog";
import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import { Check, Copy, Loader2, Plus, Trash2 } from "lucide-react";
import { api } from "@/lib/api";
import { fetchSpaces, type SpaceItem } from "@/lib/spaces";
import { SettingsHeader, TableActions } from "@/components/settings-shell";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";
import { PageLoading } from "@/components/ui/progress-linear";
import { SearchField } from "@/components/ui/search-field";
import { useFuzzySearch } from "@/hooks/use-fuzzy-search";

type KeyRow = {
  id: string;
  name: string;
  keyPrefix: string;
  spaceId?: string | null;
  scopes?: string[];
  lastUsedAt?: string | null;
  createdAt: string;
};

export default function KeysPage() {
  const { confirm } = useConfirmDialog();
  const [rows, setRows] = useState<KeyRow[]>([]);
  const [spaces, setSpaces] = useState<SpaceItem[]>([]);
  const [loadFailed, setLoadFailed] = useState(false);
  const [loading, setLoading] = useState(true);
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const [created, setCreated] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const [busy, setBusy] = useState(false);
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
      setLoadFailed(false);
      setRows(keysRes);
      setSpaces(spacesRes);
    } catch (err) {
      setLoadFailed(true);
      toast.error(err instanceof Error ? err.message : String(err));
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
      toast.success("密钥已撤销");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setDeletingId(null);
    }
  }

  function renderScopeCell(row: KeyRow) {
    const spaceId = row.spaceId?.trim() || "";
    const scopes = (row.scopes ?? []).filter(Boolean);
    const customScopes =
      scopes.length > 0 && !scopes.includes("*") ? scopes.join(", ") : null;

    if (spaceId) {
      const spaceLabel = spaceNameById.get(spaceId) ?? "名称不可用";
      return (
        <div className="flex flex-wrap items-center gap-2 text-xs">
          <span>Space · {spaceLabel}</span>
          {customScopes ? (
            <code className="text-[13px] text-muted-foreground">{customScopes}</code>
          ) : null}
        </div>
      );
    }

    if (customScopes) {
      return (
        <code className="text-[13px] text-muted-foreground">{customScopes}</code>
      );
    }

    return <span className="text-xs text-muted-foreground">整个团队</span>;
  }

  return (
    <div className="settings-page">
      <SettingsHeader
        title="API 密钥"
        actions={
          <Button
            size="sm"
            onClick={() => {
              setCreated(null);
              setCopied(false);
              setName("");
              setOpen(true);
            }}
          >
            <Plus />
            新建密钥
          </Button>
        }
      />

      {loading ? (
        <PageLoading />
      ) : loadFailed ? (
        <Button variant="outline" onClick={() => void load()}>重新加载密钥</Button>
      ) : !rows.length ? (
        <p className="text-sm text-muted-foreground">暂无 API 密钥</p>
      ) : (
        <>
          {rows.length > 5 || q ? (
            <SearchField
              value={q}
              onValueChange={setQ}
              placeholder="搜索 API 密钥"
              className="max-w-sm"
            />
          ) : null}
          <Table data-records data-actions>
            <TableHeader>
              <TableRow>
                <TableHead>密钥</TableHead>
                <TableHead>范围</TableHead>
                <TableHead>最近使用</TableHead>
                <TableHead className="w-12"><span className="sr-only">操作</span></TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {filtered.map((r) => (
                <TableRow key={r.id}>
                  <TableCell>
                    <div className="font-medium">{r.name}</div>
                    <code className="text-[13px] text-muted-foreground">{r.keyPrefix}…</code>
                  </TableCell>
                  <TableCell data-label="范围">{renderScopeCell(r)}</TableCell>
                  <TableCell data-label="最近使用" className="text-[13px] text-muted-foreground">
                    {r.lastUsedAt ? new Date(r.lastUsedAt).toLocaleString() : "从未使用"}
                  </TableCell>
                  <TableCell>
                    <TableActions>
                      <Button
                        size="icon-sm"
                        variant="ghost"
                        className="text-muted-foreground hover:text-destructive"
                        disabled={deletingId === r.id}
                        aria-label={`撤销 ${r.name}`}
                        title="撤销"
                        onClick={() => void revokeKey(r)}
                      >
                        {deletingId === r.id ? (
                          <Loader2 className="size-3.5 animate-spin" />
                        ) : (
                          <Trash2 className="size-3.5" />
                        )}
                      </Button>
                    </TableActions>
                  </TableCell>
                </TableRow>
              ))}
              {!filtered.length ? (
                <TableRow>
                  <TableCell colSpan={4} className="py-10 text-center text-muted-foreground">
                    {`没有匹配「${q}」的密钥`}
                  </TableCell>
                </TableRow>
              ) : null}
            </TableBody>
          </Table>
        </>
      )}

      <Dialog open={open} onOpenChange={setOpen}>
        <SettingsDialogContent>
          <DialogHeader>
            <DialogTitle>{created ? "密钥已创建" : "新建 API 密钥"}</DialogTitle>
            <DialogDescription className={created ? undefined : "sr-only"}>
              {created ? "密钥明文仅显示一次，请妥善保存。" : "创建新的租户 API 密钥"}
            </DialogDescription>
          </DialogHeader>
          {created ? (
            <div className="space-y-3">
              <code className="block break-all rounded-[6px] bg-muted px-3 py-3 font-mono text-xs ring-1 ring-border/65">
                {created}
              </code>
              <DialogFooter className="gap-2 sm:justify-between">
                <Button
                  type="button"
                  variant="outline"
                  onClick={async () => {
                    await navigator.clipboard.writeText(created);
                    setCopied(true);
                    toast.success("已复制密钥");
                  }}
                >
                  {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
                  {copied ? "已复制" : "复制"}
                </Button>
                <Button onClick={() => setOpen(false)}>完成</Button>
              </DialogFooter>
            </div>
          ) : (
            <form
              className="space-y-3"
              onSubmit={async (e) => {
                e.preventDefault();
                setBusy(true);
                try {
                  const res = await api<{ rawKey: string }>("/api/api-keys", {
                    method: "POST",
                    json: { name: name.trim() || "api-key" },
                  });
                  setCreated(res.rawKey);
                  setCopied(false);
                  await load();
                } catch (err) {
                  toast.error(err instanceof Error ? err.message : String(err));
                } finally {
                  setBusy(false);
                }
              }}
            >
              <div className="space-y-2">
                <Label htmlFor="key-name">名称</Label>
                <Input
                  id="key-name"
                  value={name}
                  placeholder="例如 cli-script"
                  onChange={(e) => setName(e.target.value)}
                  autoFocus
                />
              </div>
              <DialogFooter>
                <Button type="button" variant="outline" onClick={() => setOpen(false)}>
                  取消
                </Button>
                <Button type="submit" disabled={busy}>
                  {busy ? <Loader2 className="animate-spin" /> : null}
                  创建
                </Button>
              </DialogFooter>
            </form>
          )}
        </SettingsDialogContent>
      </Dialog>
    </div>
  );
}
