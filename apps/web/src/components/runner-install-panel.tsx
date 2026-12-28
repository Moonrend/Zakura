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
  if (!token || !nodeId || !shell || !powershell || shell.includes(token) || powershell.includes(token)) {
    return <p role="status" className="text-sm text-destructive">无法生成安全安装命令，请检查服务端版本和 HTTPS 配置。</p>;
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
      <details className="text-sm text-muted-foreground [overflow-wrap:anywhere]">
        <summary className="cursor-pointer">安装前请配置节点证书</summary>
        <p className="mt-2">请将签发标识交给管理员，为这台设备离线签发证书。</p>
        <Button type="button" variant="outline" className="mt-2"
          onClick={() => void copy(nodeId, "已复制签发标识，请交给管理员。请勿发送节点令牌。")}>复制签发标识</Button>
        <p className="mt-2">
          确认系统信任下载站点后，用绝对路径设置 <code>ZAKURA_AGENT_CERT_FILE</code> 和 <code>ZAKURA_AGENT_KEY_FILE</code>。
          私有 CA 另设 <code>ZAKURA_AGENT_CA_FILE</code>。请确保服务账户可读取这些文件。
        </p>
        {install.enableTailscale && (
          <p className="mt-2">请预装支持从文件读取认证密钥的 Tailscale 命令行工具。Windows 需手动加入网络。</p>
        )}
      </details>
      <div className="flex flex-wrap gap-2">
        <Button type="button" variant="outline" aria-label="复制 Linux / macOS 安装命令"
          onClick={() => void copy(shell, "已复制，请在目标设备的终端中运行。看到 Runner token 提示后再复制令牌。")}>Linux / macOS</Button>
        <Button type="button" variant="outline" aria-label="复制 Windows 安装命令"
          onClick={() => void copy(powershell, "已复制，请在目标设备的 PowerShell 中运行。看到 Runner token 提示后再复制令牌。")}>Windows</Button>
        <Button type="button" variant="outline"
          onClick={() => void copy(token, "令牌已复制。请仅粘贴到 Runner token 提示处，用完后清空剪贴板。")}>复制节点令牌</Button>
      </div>
      <p role="status" className="text-sm text-muted-foreground">
        {feedback || "先运行安装命令，看到 Runner token 提示后再粘贴令牌。请勿分享令牌。"}
      </p>
    </div>
  );
}
