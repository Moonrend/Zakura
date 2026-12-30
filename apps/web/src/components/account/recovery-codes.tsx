"use client";

import { toast } from "sonner";
import { Copy, Download } from "lucide-react";
import { Button } from "@/components/ui/button";

export function RecoveryCodesView({ codes }: { codes: string[] }) {
  const text = codes.join("\n");

  async function copy() {
    await navigator.clipboard.writeText(text);
    toast.success("已复制恢复码");
  }

  function download() {
    const blob = new Blob(
      [`Zakura 登录恢复码\n每个只能用一次，用完即作废。请离线保存。\n\n${text}\n`],
      { type: "text/plain;charset=utf-8" },
    );
    const url = URL.createObjectURL(blob);
    const a = document.createElement("a");
    a.href = url;
    a.download = "zakura-recovery-codes.txt";
    a.click();
    URL.revokeObjectURL(url);
  }

  return (
    <div className="flex flex-col gap-3">
      <ul className="grid grid-cols-2 gap-x-4 gap-y-1.5 rounded-xl border border-border px-4 py-3 font-mono text-body tabular-nums">
        {codes.map((code) => (
          <li key={code}>{code}</li>
        ))}
      </ul>
      <div className="flex flex-wrap gap-2">
        <Button size="compact" variant="secondary" type="button" leadingIcon={Copy} onClick={() => void copy()}>
          复制
        </Button>
        <Button size="compact" variant="secondary" type="button" leadingIcon={Download} onClick={download}>
          下载
        </Button>
      </div>
    </div>
  );
}
