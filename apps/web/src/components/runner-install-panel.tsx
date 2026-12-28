"use client";

import { useState } from "react";
import { Button } from "@/components/ui/button";
import type { RunnerInstallPackage } from "@/lib/runners";

export function RunnerInstallPanel({ install, compact }: {
  install: RunnerInstallPackage;
  compact?: boolean;
}) {
  const [feedback, setFeedback] = useState("");
  const shell = install.installCurl?.trim();
  const powershell = install.installPs1?.trim();
  const token = install.installToken;
  const nodeId = install.nodeId;
  // Older packages embed the token in the URL. Never copy those commands.
  if (!token?.startsWith("ins_") || !nodeId || !shell || !powershell || shell.includes(token) || powershell.includes(token)) {
    const message = token?.startsWith("rnr_")
      ? "服务器返回了旧版设备令牌。请管理员核对前后端版本，并在 Zakura Server 启用设备证书签发。"
      : "无法生成安全安装命令。请管理员检查 Zakura Server 的设备证书和 HTTPS 地址。";
    return <p role="status" className="text-sm text-destructive">{message}</p>;
  }

  async function copy(value: string, message: string) {
    try {
      await navigator.clipboard.writeText(value);
      setFeedback(message);
    } catch {
      setFeedback("复制失败，请允许浏览器访问剪贴板后重试。");
    }
  }

  return (
    <div className={compact ? "space-y-2" : "space-y-3"}>
      <p className="text-sm">{install.needsReinstall ? "复制重装命令" : "复制安装命令"}</p>
      <p className="text-sm text-muted-foreground">
        在目标设备运行命令，看到 <code>Runner token</code> 后再粘贴一次性授权码。授权码自生成起 15 分钟有效，仅限此设备使用。输入时不会显示字符。
      </p>
      {install.enableTailscale && (
        <p className="text-sm text-muted-foreground">组网需预装 Tailscale 命令行工具。Windows 请先加入网络。</p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button type="button" variant="outline" aria-label="复制 Linux / macOS 安装命令"
          onClick={() => void copy(shell, "已复制，请在目标设备的终端中运行。看到 Runner token 提示后再复制授权码。")}>Linux / macOS</Button>
        <Button type="button" variant="outline" aria-label="复制 Windows 安装命令"
          onClick={() => void copy(powershell, "已复制，请在目标设备的 PowerShell 中运行。看到 Runner token 提示后再复制授权码。")}>Windows</Button>
        <Button type="button" variant="outline"
          onClick={() => void copy(token, "授权码已复制。请仅粘贴到 Runner token 提示处，用完后清空剪贴板。")}>复制一次性授权码</Button>
      </div>
      <p role="status" className="text-sm text-muted-foreground">
        {feedback || "请勿分享授权码。安装完成后，设备会自动连接并续期。"}
      </p>
    </div>
  );
}
