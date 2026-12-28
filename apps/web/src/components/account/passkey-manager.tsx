"use client";

import { SettingsDialogContent } from "@/components/settings-dialog";
import { useCallback, useEffect, useState } from "react";
import { Loader2 } from "lucide-react";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { formatWhen } from "@/lib/device-from-ua";
import { Button } from "@/components/ui/button";
import { useConfirmDialog } from "@/components/ui/confirm-dialog";
import {
  Dialog,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

type Credential = { id: string; name: string | null; createdAt: string };

function errMessage(err: unknown) {
  return err instanceof Error ? err.message : String(err);
}

export function PasskeyManagerDialog({
  open,
  onOpenChange,
  onChanged,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onChanged: () => void;
}) {
  const { confirm } = useConfirmDialog();
  const [credentials, setCredentials] = useState<Credential[]>([]);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const [addOpen, setAddOpen] = useState(false);
  const [name, setName] = useState("");
  const [addBusy, setAddBusy] = useState(false);
  const [addError, setAddError] = useState<string | null>(null);

  const [renameTarget, setRenameTarget] = useState<Credential | null>(null);
  const [editingName, setEditingName] = useState("");
  const [renameBusy, setRenameBusy] = useState(false);
  const [renameError, setRenameError] = useState<string | null>(null);

  const loadCredentials = useCallback(async () => {
    setLoading(true);
    try {
      const res = await api<{ credentials: Credential[] }>("/api/me/mfa", {
        cacheTtlMs: false,
      });
      setCredentials(res.credentials);
    } catch (err) {
      setError(errMessage(err));
    } finally {
      setLoading(false);
    }
  }, []);

  useEffect(() => {
    if (!open) {
      setAddOpen(false);
      setName("");
      setAddError(null);
      setRenameTarget(null);
      setEditingName("");
      setRenameError(null);
      setError(null);
      return;
    }
    void loadCredentials();
  }, [open, loadCredentials]);

  async function add() {
    setAddBusy(true);
    setAddError(null);
    try {
      const { startRegistration } = await import("@simplewebauthn/browser");
      const options = await api<Record<string, unknown>>(
        "/api/me/mfa/webauthn/register/options",
        {
          method: "POST",
        },
      );
      const json =
        (options as { publicKey?: Record<string, unknown> }).publicKey ?? options;
      const response = await startRegistration({ optionsJSON: json } as never);
      await api("/api/me/mfa/webauthn/register", {
        method: "POST",
        json: { response, name: name.trim() || "Passkey" },
      });
      setName("");
      setAddOpen(false);
      await loadCredentials();
      onChanged();
      toast.success("已添加通行密钥");
    } catch (err) {
      if (err instanceof Error && err.name === "NotAllowedError") return;
      setAddError(errMessage(err));
    } finally {
      setAddBusy(false);
    }
  }

  async function rename(id: string) {
    setRenameBusy(true);
    setRenameError(null);
    try {
      await api(`/api/me/mfa/webauthn/${id}`, {
        method: "PATCH",
        json: { name: editingName.trim() },
      });
      setRenameTarget(null);
      setEditingName("");
      await loadCredentials();
      onChanged();
      toast.success("已重命名通行密钥");
    } catch (err) {
      setRenameError(errMessage(err));
    } finally {
      setRenameBusy(false);
    }
  }

  async function remove(credential: Credential) {
    const ok = await confirm({
      title: "删除这把通行密钥？",
      description: "删除后，这台设备不能再用它登录。",
      confirmLabel: "删除",
    });
    if (!ok) return;
    setError(null);
    try {
      await api(`/api/me/mfa/webauthn/${credential.id}`, { method: "DELETE" });
      await loadCredentials();
      onChanged();
      toast.success("已删除通行密钥");
    } catch (err) {
      toast.error(errMessage(err));
    }
  }

  return (
    <>
      <Dialog open={open} onOpenChange={onOpenChange}>
        <SettingsDialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>通行密钥</DialogTitle>
            <DialogDescription>
              使用指纹、面容或硬件密钥登录或完成两步验证。
            </DialogDescription>
          </DialogHeader>

          {loading ? (
            <div className="flex items-center justify-center py-6 text-muted-foreground">
              <Loader2 className="size-4 animate-spin" />
            </div>
          ) : credentials.length === 0 ? (
            <p className="py-2 text-sm text-muted-foreground">暂无通行密钥</p>
          ) : (
            <div className="divide-y divide-border/60">
              {credentials.map((credential) => (
                <div
                  key={credential.id}
                  className="flex items-center justify-between gap-2 py-2.5 first:pt-0 last:pb-0"
                >
                  <div className="min-w-0">
                    <div className="truncate text-sm">
                      {credential.name || "Passkey"}
                    </div>
                    <div className="text-xs text-muted-foreground">
                      {formatWhen(credential.createdAt)}
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => {
                        setRenameTarget(credential);
                        setEditingName(credential.name ?? "");
                        setRenameError(null);
                      }}
                    >
                      重命名
                    </Button>
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => void remove(credential)}
                    >
                      删除
                    </Button>
                  </div>
                </div>
              ))}
            </div>
          )}

          {error ? <p className="text-sm text-destructive">{error}</p> : null}

          <DialogFooter>
            <Button variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button
              onClick={() => {
                setName("");
                setAddError(null);
                setAddOpen(true);
              }}
            >
              添加通行密钥
            </Button>
          </DialogFooter>
        </SettingsDialogContent>
      </Dialog>

      <Dialog
        open={addOpen}
        onOpenChange={(next) => {
          if (!addBusy) {
            setAddOpen(next);
            if (!next) {
              setName("");
              setAddError(null);
            }
          }
        }}
      >
        <SettingsDialogContent className="sm:max-w-sm">
          <DialogHeader>
            <DialogTitle>添加通行密钥</DialogTitle>
            <DialogDescription>
              继续后，系统会验证你的身份。
            </DialogDescription>
          </DialogHeader>

          <div className="space-y-1.5">
            <Label htmlFor="passkey-new-name">设备名称</Label>
            <Input
              id="passkey-new-name"
              autoFocus
              value={name}
              placeholder="Passkey"
              maxLength={40}
              onChange={(e) => setName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && !addBusy) void add();
              }}
            />
          </div>

          {addError ? <p className="text-xs text-destructive">{addError}</p> : null}

          <DialogFooter>
            <Button
              variant="outline"
              disabled={addBusy}
              onClick={() => setAddOpen(false)}
            >
              取消
            </Button>
            <Button disabled={addBusy} onClick={() => void add()}>
              {addBusy ? <Loader2 className="size-3.5 animate-spin" /> : null}
              继续验证
            </Button>
          </DialogFooter>
        </SettingsDialogContent>
      </Dialog>

      <Dialog
        open={Boolean(renameTarget)}
        onOpenChange={(next) => {
          if (!renameBusy && !next) {
            setRenameTarget(null);
            setEditingName("");
            setRenameError(null);
          }
        }}
      >
        <SettingsDialogContent className="sm:max-w-sm">
          <DialogHeader>
            <DialogTitle>重命名通行密钥</DialogTitle>
            <DialogDescription className="sr-only">
              修改通行密钥名称
            </DialogDescription>
          </DialogHeader>

          <div className="space-y-1.5">
            <Label htmlFor="passkey-rename-input">名称</Label>
            <Input
              id="passkey-rename-input"
              autoFocus
              maxLength={40}
              value={editingName}
              onChange={(e) => setEditingName(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter" && renameTarget && !renameBusy) {
                  void rename(renameTarget.id);
                }
              }}
            />
          </div>

          {renameError ? (
            <p className="text-xs text-destructive">{renameError}</p>
          ) : null}

          <DialogFooter>
            <Button
              variant="outline"
              disabled={renameBusy}
              onClick={() => setRenameTarget(null)}
            >
              取消
            </Button>
            <Button
              disabled={renameBusy || !editingName.trim()}
              onClick={() => renameTarget && void rename(renameTarget.id)}
            >
              {renameBusy ? <Loader2 className="size-3.5 animate-spin" /> : null}
              保存
            </Button>
          </DialogFooter>
        </SettingsDialogContent>
      </Dialog>
    </>
  );
}
