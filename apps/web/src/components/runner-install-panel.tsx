"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Tabs, TabsItem } from "@/components/ui/tabs";
import type { RunnerInstallPackage } from "@/lib/runners";

export function RunnerInstallPanel({ install }: {
  install: RunnerInstallPackage;
  /** @deprecated The panel has one layout. */
  compact?: boolean;
}) {
  const [feedback, setFeedback] = useState("");
  const [windows, setWindows] = useState(false);
  if (install.mode === "dev" && install.devCommand) return <DevInstallPanel command={install.devCommand} />;
  const shell = install.installCurl?.trim();
  const powershell = install.installPs1?.trim();
  const token = install.installToken;
  const nodeId = install.nodeId;
  if (!token || !/^ins_\d+_[\w-]{43}$/.test(token) || !nodeId || !shell || !powershell ||
      [shell, powershell].some(command => !command.includes(`'${token}'`) || /[\r\n]|[?&](?:access_)?token=/i.test(command))) {
    const message = token?.startsWith("rnr_")
      ? "服务器返回了旧版设备令牌。请管理员核对前后端版本，并在 Zakura Server 启用设备证书签发。"
      : "无法生成安全安装命令。请管理员检查 Zakura Server 的设备证书和 HTTPS 地址。";
    return <p role="status" className="text-body text-destructive">{message}</p>;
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
    <div className="flex min-w-0 flex-col gap-2">
      <Tabs size="compact" selectedIndex={windows ? 1 : 0} aria-label="安装平台"
        onSelect={(index) => { setWindows(index === 1); setFeedback(""); }}>
        <TabsItem index={0} label="Linux / macOS" />
        <TabsItem index={1} label="Windows" />
      </Tabs>
      <div className="flex min-w-0 gap-2">
        <Input aria-label="安装命令" readOnly spellCheck={false} value={command} className="min-w-0 flex-1 font-mono"
          onFocus={(event) => event.currentTarget.select()} />
        <Button variant="secondary" onClick={() => void copy()}>复制</Button>
      </div>
      <p role="status" className="text-caption text-muted-foreground">
        {feedback || "命令含一次性令牌，终端历史可能保留它，请勿分享。"}
        {!feedback && install.installExpires ? `${new Date(install.installExpires * 1000).toLocaleTimeString()} 前有效。` : ""}
      </p>
      {install.enableTailscale && (
        <p className="text-caption text-muted-foreground">需先在设备上安装 Tailscale 命令行工具。Windows 请先加入网络。</p>
      )}
    </div>
  );
}

/** Local development: the server runs plain HTTP on loopback, so the agent runs from source on this machine. */
function DevInstallPanel({ command }: { command: string }) {
  const [feedback, setFeedback] = useState("");
  async function copy() {
    try {
      await navigator.clipboard.writeText(command);
      setFeedback("已复制，请在仓库根目录的终端中运行。");
    } catch {
      setFeedback("复制失败，请允许浏览器访问剪贴板后重试。");
    }
  }
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <div className="flex min-w-0 gap-2">
        <Input aria-label="本地开发启动命令" readOnly spellCheck={false} value={command} className="min-w-0 flex-1 font-mono"
          onFocus={(event) => event.currentTarget.select()} />
        <Button variant="secondary" onClick={() => void copy()}>复制</Button>
      </div>
      <p role="status" className="text-caption text-muted-foreground">
        {feedback || "本地开发模式：在本机的仓库根目录运行此命令，代理会通过 localhost 连接。远程设备需要服务器配置 HTTPS 和设备证书。"}
      </p>
    </div>
  );
}
