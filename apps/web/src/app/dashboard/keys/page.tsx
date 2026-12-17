"use client";

import { useCallback, useEffect, useMemo, useState } from "react";
import { toast } from "sonner";
import { Check, Copy, Loader2, Plus, Trash2 } from "lucide-react";
import { api } from "@/lib/api";
import { fetchSpaces, type SpaceItem } from "@/lib/spaces";
import { SettingsHeader, TableActions } from "@/components/settings-shell";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Dialog,
  DialogContent,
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
      setRows(keysRes);
      setSpaces(spacesRes);
    } catch (err) {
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
      const spaceLabel = spaceNameById.get(spaceId) ?? spaceId.slice(0, 8);
      return (
        <div className="flex flex-wrap items-center gap-1.5 text-xs">
          <Badge variant="secondary">Space · {spaceLabel}</Badge>
          {customScopes ? (
            <code className="text-[11px] text-muted-foreground">{customScopes}</code>
          ) : null}
        </div>
      );
    }

    if (customScopes) {
      return (
        <code className="text-[11px] text-muted-foreground">{customScopes}</code>
      );
    }

    return <span className="text-xs text-muted-foreground">租户全局</span>;
  }

  return (
    <div className="settings-page">
      <SettingsHeader
        title="API 密钥"
        description="用于 CLI、自动化脚本与外部客户端鉴权"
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
            新建
          </Button>
        }
      />

      {loading ? (
        <PageLoading />
      ) : (
        <>
          {rows.length > 5 ? (
            <SearchField
              value={q}
              onValueChange={setQ}
              placeholder="搜索 API 密钥"
              className="max-w-sm"
            />
          ) : null}
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>名称</TableHead>
                <TableHead>前缀</TableHead>
                <TableHead>范围</TableHead>
                <TableHead>最近使用</TableHead>
                <TableHead>创建时间</TableHead>
                <TableHead className="w-12" />
              </TableRow>
            </TableHeader>
            <TableBody>
              {filtered.map((r) => (
                <TableRow key={r.id}>
                  <TableCell className="font-medium">{r.name}</TableCell>
                  <TableCell>
                    <code className="text-[11px] text-muted-foreground">{r.keyPrefix}…</code>
                  </TableCell>
                  <TableCell>{renderScopeCell(r)}</TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    {r.lastUsedAt ? new Date(r.lastUsedAt).toLocaleString() : "—"}
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    {new Date(r.createdAt).toLocaleString()}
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
                  <TableCell colSpan={6} className="py-10 text-center text-muted-foreground">
                    {rows.length ? `没有匹配「${q}」的密钥` : "暂无 API 密钥"}
                  </TableCell>
                </TableRow>
              ) : null}
            </TableBody>
          </Table>
        </>
      )}

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{created ? "Key 已创建" : "新建 API 密钥"}</DialogTitle>
            <DialogDescription className={created ? undefined : "sr-only"}>
              {created ? "密钥明文仅显示一次，请妥善保存。" : "创建新的租户 API 密钥"}
            </DialogDescription>
          </DialogHeader>
          {created ? (
            <div className="space-y-3">
              <code className="block break-all rounded-xl bg-surface-2/60 px-3 py-2.5 font-mono text-xs ring-1 ring-border/65">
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
              <div className="space-y-1.5">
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
        </DialogContent>
      </Dialog>
    </div>
  );
}
