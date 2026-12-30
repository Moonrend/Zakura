"use client";

import { useState } from "react";
import { api } from "@/lib/api";
import { errorMessage } from "@/lib/admin";
import { Button } from "@/components/ui/button";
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

export function RenameTenantDialog({
  tenant,
  open,
  onOpenChange,
  onSaved,
}: {
  tenant: { id: string; name: string } | null;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSaved: (name: string) => void;
}) {
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [initialisedFor, setInitialisedFor] = useState<string | null>(null);

  if (open && tenant && initialisedFor !== tenant.id) {
    setInitialisedFor(tenant.id);
    setName(tenant.name);
    setError(null);
  }
  if (!open && initialisedFor !== null) setInitialisedFor(null);

  async function submit() {
    const next = name.trim();
    if (!tenant || !next) return;
    if (next === tenant.name) {
      onOpenChange(false);
      return;
    }
    setBusy(true);
    setError(null);
    try {
      await api(`/api/admin/tenants/${tenant.id}`, { method: "PATCH", json: { name: next } });
      onSaved(next);
      onOpenChange(false);
    } catch (err) {
      setError(errorMessage(err));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={(next) => !busy && onOpenChange(next)}>
      <DialogContent size="sm">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            void submit();
          }}
        >
          <DialogHeader>
            <DialogTitle className="pr-7">重命名团队</DialogTitle>
            <DialogDescription className="sr-only">修改团队显示名称</DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel htmlFor="rename-tenant">团队名称</FieldLabel>
            <Input id="rename-tenant" value={name} onChange={(e) => setName(e.target.value)} autoFocus />
          </Field>
          {error ? (
            <p role="alert" className="mt-4 text-caption text-destructive wrap-anywhere">
              {error}
            </p>
          ) : null}
          <DialogFooter>
            <Button type="button" variant="secondary" disabled={busy} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" loading={busy} disabled={!name.trim()}>
              保存
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
