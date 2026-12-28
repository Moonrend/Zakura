"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import type { RunnerInstallPackage } from "@/lib/runners";

export function RunnerInstallPanel({ install, compact }: {
  install: RunnerInstallPackage;
  compact?: boolean;
}) {
  const [feedback, setFeedback] = useState("");
  const [windows, setWindows] = useState(false);
  const shell = install.installCurl?.trim();
  const powershell = install.installPs1?.trim();
  const token = install.installToken;
  const nodeId = install.nodeId;
  if (!token || !/^ins_\d+_[\w-]{43}$/.test(token) || !nodeId || !shell || !powershell ||
      [shell, powershell].some(command => !command.includes(`'${token}'`) || /[\r\n]|[?&](?:access_)?token=/i.test(command))) {
    const message = token?.startsWith("rnr_")
      ? "服务器返回了旧版设备令牌。请管理员核对前后端版本，并在 Zakura Server 启用设备证书签发。"
      : "无法生成安全安装命令。请管理员检查 Zakura Server 的设备证书和 HTTPS 地址。";
    return <p role="status" className="text-sm text-destructive">{message}</p>;
  }

  const command = windows ? powershell : shell;
  async function copy() {
    try {
      await navigator.clipboard.writeText(command);
      setFeedback(`已复制，请在目标设备的${windows ? " PowerShell " : "终端"}中运行。`);
    } catch {
      setFeedback("复制失败，请允许浏览器访问剪贴板后重试。");
    }
  }

  return (
    <div className={compact ? "space-y-2" : "space-y-3"}>
      <div className="flex items-center gap-1" role="group" aria-label="安装平台">
        {([false, true] as const).map(win => <Button key={String(win)} type="button" size="sm" aria-pressed={windows === win}
          variant={windows === win ? "secondary" : "ghost"} onClick={() => { setWindows(win); setFeedback(""); }}>
          {win ? "Windows" : "Linux / macOS"}
        </Button>)}
      </div>
      <input aria-label="安装命令" readOnly spellCheck={false} value={command} onFocus={e => e.currentTarget.select()}
        className="w-full min-w-0 rounded-md border bg-muted/50 px-3 py-2 font-mono text-xs focus-visible:ring-2 focus-visible:ring-ring" />
      {install.enableTailscale && (
        <p className="text-sm text-muted-foreground">组网需预装 Tailscale 命令行工具。Windows 请先加入网络。</p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="button" onClick={() => void copy()}>复制安装命令</Button>
        <span role="status" className="self-center text-xs text-muted-foreground">{feedback || (install.installExpires && `${new Date(install.installExpires * 1000).toLocaleTimeString()} 前有效`)}</span>
      </div>
      <p className="text-sm text-muted-foreground">
        命令含一次性令牌，终端历史可能保留它。请勿分享。安装后设备会自动连接并升级。
      </p>
    </div>
  );
}
