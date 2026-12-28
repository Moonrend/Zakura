"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import type { RunnerInstallPackage } from "@/lib/runners";

export function RunnerInstallPanel({ install, compact }: {
  install: RunnerInstallPackage;
  compact?: boolean;
}) {
  const [feedback, setFeedback] = useState("");
  const shell = install.installCurl?.trim() || (install.installShUrl
    ? `curl -fsSL ${JSON.stringify(install.installShUrl)} | sh` : "");
  const powershell = install.installPs1?.trim() || (install.installPs1Url
    ? `iex (iwr -UseBasicParsing ${JSON.stringify(install.installPs1Url)}).Content` : "");

  // Installation URLs contain credentials. Only put the chosen command on the clipboard.
  async function copy(command: string, terminal: string) {
    try {
      await navigator.clipboard.writeText(command);
      setFeedback(`已复制，请在目标设备的${terminal}中运行。`);
    } catch {
      setFeedback("复制失败，请允许浏览器访问剪贴板后重试。");
    }
  }

  return (
    <div className={compact ? "space-y-2" : "space-y-3"}>
      <p className="text-sm">{install.needsReinstall ? "复制重装命令" : "复制安装命令"}</p>
      <div className="flex flex-wrap gap-2">
        <Button type="button" className="rounded-[6px]" variant="outline" disabled={!shell}
          aria-label="复制 Linux / macOS 安装命令" onClick={() => void copy(shell, "终端")}>Linux / macOS</Button>
        <Button type="button" className="rounded-[6px]" variant="outline" disabled={!powershell}
          aria-label="复制 Windows 安装命令" onClick={() => void copy(powershell, " PowerShell ")}>Windows</Button>
      </div>
      <p role="status" className="text-sm text-muted-foreground">
        {!shell && !powershell ? "无法生成安装命令，请重新获取。" : feedback || "命令含连接凭据，请勿分享。"}
      </p>
    </div>
  );
}
