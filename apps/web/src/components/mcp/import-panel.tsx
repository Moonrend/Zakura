"use client";

import { useEffect, useMemo, useState } from "react";
import { fetchSpaces, type SpaceItem } from "@/lib/spaces";
import { useRouter } from "next/navigation";
import { toast } from "sonner";
import { api } from "@/lib/api";
import { validateSaaSEndpointUrl } from "@/lib/saas-policy";
import { fromStdioPackage } from "@/lib/mcp-config";
import {
  listenMcpOauthCallback,
  navigateOauthTab,
  prepareOauthTab,
} from "@/lib/mcp-oauth";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";

type Mode = "url" | "vscode" | "stdio";
type AuthMode = "none" | "apiKey" | "oauth";

type ParsedEntry = {
  key: string;
  kind: "http" | "stdio";
  name: string;
  mcpUrl?: string;
  command?: string;
  args?: string[];
  packageManager?: string;
  importPreview: {
    providerId: string;
    name: string;
    slug: string;
  };
};

const VSCODE_EXAMPLE = `{
  "mcpServers": {
    "github": {
      "url": "https://api.githubcopilot.com/mcp/",
      "headers": {
        "Authorization": "Bearer YOUR_TOKEN"
      }
    },
    "filesystem": {
      "command": "npx",
      "args": ["-y", "@modelcontextprotocol/server-filesystem", "/data"]
    },
    "markitdown": {
      "command": "uvx",
      "args": ["markitdown-mcp"]
    }
  }
}`;

function guessNameFromUrl(url: string): string {
  try {
    return new URL(url).hostname.replace(/^www\./, "");
  } catch {
    return "MCP";
  }
}

type McpImportPanelProps = {
  /** 嵌入 onboarding 时不跳出当前流程。 */
  embedded?: boolean;
  isSaaS: boolean;
  onComplete?: (result: { instanceIds: string[] }) => void;
};

export function McpImportPanel({
  embedded = false,
  isSaaS,
  onComplete,
}: McpImportPanelProps) {
  const router = useRouter();
  const [mode, setMode] = useState<Mode>("url");
  const [busy, setBusy] = useState(false);
  const [spaces, setSpaces] = useState<SpaceItem[] | null>(null);
  const [spaceError, setSpaceError] = useState<string | null>(null);
  const [retry, setRetry] = useState(0);
  const [spaceId, setSpaceId] = useState("");
  useEffect(() => {
    let cancelled = false;
    setSpaceError(null);
    void fetchSpaces().then(
      (rows) => { if (!cancelled) setSpaces(rows); },
      (err: unknown) => {
        if (!cancelled) setSpaceError(err instanceof Error ? err.message : String(err));
      },
    );
    return () => { cancelled = true; };
  }, [retry]);
  function owningSpace() {
    if (!spaceId) throw new Error("请选择所属空间");
    return spaceId;
  }

  const [mcpUrl, setMcpUrl] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [authMode, setAuthMode] = useState<AuthMode>("none");
  const [apiKey, setApiKey] = useState("");
  const [headerName, setHeaderName] = useState("Authorization");
  const [startAfter, setStartAfter] = useState(true);

  const [vscodeJson, setVscodeJson] = useState("");
  const [parsed, setParsed] = useState<ParsedEntry[] | null>(null);
  const [selectedKeys, setSelectedKeys] = useState<Set<string>>(new Set());

  const [stdioManager, setStdioManager] = useState<"npm" | "pypi">("npm");
  const [packages, setPackages] = useState({
    npm: { pkg: "@modelcontextprotocol/server-filesystem", args: "/data", name: "" },
    pypi: { pkg: "markitdown-mcp", args: "", name: "" },
  });
  const { pkg: stdioPkg, args: stdioExtraArgs, name: stdioName } = packages[stdioManager];
  function updatePackage(change: Partial<typeof packages.npm>) {
    setPackages((prev) => ({
      ...prev,
      [stdioManager]: { ...prev[stdioManager], ...change },
    }));
  }

  const spaceItems = useMemo(
    () => (spaces ?? []).map((space) => ({ value: space.id, label: space.name })),
    [spaces],
  );

  const autoName = useMemo(() => {
    if (displayName.trim()) return displayName.trim();
    if (mcpUrl.trim()) return guessNameFromUrl(mcpUrl.trim());
    return "";
  }, [displayName, mcpUrl]);

  async function importUrl() {
    if (!mcpUrl.trim()) {
      toast.error("请填写 MCP URL");
      return;
    }
    const saasErr = validateSaaSEndpointUrl(mcpUrl.trim(), isSaaS);
    if (saasErr) {
      toast.error(saasErr);
      return;
    }
    setBusy(true);
    const preparedTab = authMode === "oauth" ? prepareOauthTab() : null;
    try {
      const res = await api<{
        instance: { id: string; slug: string };
        authRequired?: boolean;
        oauth?: { ok: boolean; authorizeUrl?: string; error?: string };
        started?: boolean;
        startError?: string;
      }>("/api/mcp/import", {
        method: "POST",
        json: {
          spaceId: owningSpace(),
          mcpUrl: mcpUrl.trim(),
          name: autoName || undefined,
          authMode,
          apiKey: authMode === "apiKey" ? apiKey : "",
          headerName,
          start: authMode === "oauth" ? false : startAfter,
        },
      });

      if (authMode === "oauth") {
        if (res.oauth?.ok && res.oauth.authorizeUrl) {
          toast.message("已创建实例，请在弹出窗口完成授权");
          navigateOauthTab(preparedTab, res.oauth.authorizeUrl);
          const unsub = listenMcpOauthCallback((msg) => {
            unsub();
            if (msg.ok) {
              toast.success("OAuth 授权成功");
              onComplete?.({ instanceIds: [msg.instanceId || res.instance.id] });
              if (!embedded) {
                router.push(`/dashboard/mcp/${msg.instanceId || res.instance.id}`);
              }
            } else {
              toast.error(msg.error || "OAuth 授权失败");
              if (!embedded) router.push(`/dashboard/mcp/${res.instance.id}?oauth=1`);
            }
          });
          return;
        }
        if (preparedTab && !preparedTab.closed) preparedTab.close();
        toast.error(res.oauth?.error || "OAuth 启动失败");
        if (!embedded) router.push(`/dashboard/mcp/${res.instance.id}?oauth=1`);
        return;
      }

      if (res.authRequired) {
        toast.message("已导入，上游需要授权");
        onComplete?.({ instanceIds: [res.instance.id] });
        if (!embedded) router.push(`/dashboard/mcp/${res.instance.id}?oauth=1`);
        return;
      }

      toast.success(
        res.started
          ? `已导入 ${res.instance.slug}`
          : `已创建（${res.startError ?? "未启动"}）`,
      );
      onComplete?.({ instanceIds: [res.instance.id] });
      if (!embedded) router.push(`/dashboard/mcp/${res.instance.id}`);
    } catch (err) {
      if (preparedTab && !preparedTab.closed) preparedTab.close();
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function parseVscode() {
    setBusy(true);
    try {
      const res = await api<{ entries: ParsedEntry[] }>("/api/mcp/parse-vscode", {
        method: "POST",
        json: { config: vscodeJson },
      });
      setParsed(res.entries);
      setSelectedKeys(new Set(res.entries.map((e) => e.key)));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
      setParsed(null);
    } finally {
      setBusy(false);
    }
  }

  async function importVscode() {
    if (!parsed?.length) {
      return;
    }
    const keys = [...selectedKeys];
    if (!keys.length) {
      toast.error("请至少选择一个服务器");
      return;
    }
    if (isSaaS) {
      const unsafeEntry = parsed.find(
        (entry) =>
          keys.includes(entry.key) &&
          entry.mcpUrl &&
          validateSaaSEndpointUrl(entry.mcpUrl, true),
      );
      if (unsafeEntry) {
        toast.error(
          `${unsafeEntry.name}：SaaS 模式禁止连接本地或内网地址`,
        );
        return;
      }
    }
    setBusy(true);
    try {
      const res = await api<{
        count: number;
        results: Array<{
          instance: { id: string };
          slug: string;
          started: boolean;
          startError?: string;
        }>;
      }>("/api/mcp/import-vscode", {
        method: "POST",
        json: { config: vscodeJson, keys, start: startAfter, spaceId: owningSpace() },
      });
      toast.success(`已导入 ${res.count} 个 MCP`);
      onComplete?.({ instanceIds: res.results.map((result) => result.instance.id) });
      if (!embedded) router.push("/dashboard/mcp");
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function importStdio() {
    const pkg = stdioPkg.trim();
    if (!pkg) {
      toast.error("请填写包名");
      return;
    }
    setBusy(true);
    try {
      const extra = stdioExtraArgs
        .trim()
        .split(/\s+/)
        .filter(Boolean);
      const config = fromStdioPackage({
        name: stdioName.trim() || undefined,
        packageName: pkg,
        packageManager: stdioManager,
        extraArgs: extra,
      });
      const res = await api<{
        instance: { id: string; slug: string };
        started: boolean;
        startError?: string;
      }>("/api/mcp/import-stdio", {
        method: "POST",
        json: {
          name: config.name,
          command: config.command,
          args: config.args,
          packageManager: config.packageManager,
          start: startAfter,
          spaceId: owningSpace(),
        },
      });
      toast.success(
        res.started
          ? `已启动 ${res.instance.slug}`
          : `已创建（${res.startError ?? "未启动"}）`,
      );
      onComplete?.({ instanceIds: [res.instance.id] });
      if (!embedded) router.push(`/dashboard/mcp/${res.instance.id}`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  const startSwitch = (
    <div className="flex items-center justify-between pr-3">
      <Label htmlFor="mcp-start">导入后启动</Label>
      <Switch id="mcp-start" checked={startAfter} onCheckedChange={setStartAfter} />
    </div>
  );

  return (
    <div className="space-y-4">
      <div className="space-y-2">
        <Label htmlFor="mcp-owner-space">所属空间</Label>
        <Select
          value={spaceId || null}
          onValueChange={(value) => setSpaceId(value ?? "")}
          items={spaceItems}
          disabled={busy || !spaceItems.length}
        >
          <SelectTrigger id="mcp-owner-space" className="w-full">
            <SelectValue placeholder={spaces || spaceError ? "选择空间" : "正在加载空间…"} />
          </SelectTrigger>
          <SelectContent>
            {spaceItems.map((space) => (
              <SelectItem key={space.value} value={space.value}>
                {space.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        {spaceError ? (
          <div role="alert" className="flex flex-wrap items-center gap-2">
            <span>无法加载空间。{spaceError}</span>
            <Button variant="outline" onClick={() => setRetry((count) => count + 1)}>重试</Button>
          </div>
        ) : spaces?.length === 0 ? (
          <p role="status">没有可用空间，请联系管理员。</p>
        ) : null}
        {mode !== "url" && (
          <p className="text-sm text-muted-foreground">Stdio 服务在所属空间的服务器上运行，不随聊天电脑切换。</p>
        )}
      </div>
      <div className="flex flex-wrap gap-1">
        {(
          [
            ["url", "URL"],
            ["vscode", "VS Code JSON"],
            ["stdio", "npm / uvx"],
          ] as const
        ).map(([id, label]) => (
          <Button
            key={id}
            size="sm"
            variant={mode === id ? "default" : "outline"}
            aria-pressed={mode === id}
            onClick={() => setMode(id)}
          >
            {label}
          </Button>
        ))}
      </div>

      {mode === "url" ? (
        <div className="space-y-4">
          <div className="space-y-2">
            <Label htmlFor="mcp-url">MCP URL</Label>
            <Input
              id="mcp-url"
              required
              type="url"
              placeholder="https://api.example.com/mcp"
              value={mcpUrl}
              onChange={(e) => setMcpUrl(e.target.value)}
            />
          </div>

          <div className="space-y-2">
            <Label htmlFor="mcp-name">显示名称（可选）</Label>
            <Input
              id="mcp-name"
              placeholder={autoName || "自动取自域名"}
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
            />
          </div>

          <div className="space-y-2">
            <Label>认证方式</Label>
            <div className="flex flex-wrap gap-1">
              {(
                [
                  ["none", "无"],
                  ["apiKey", "API Key"],
                  ["oauth", "OAuth 2.1 注册"],
                ] as const
              ).map(([id, label]) => (
                <Button
                  key={id}
                  size="sm"
                  variant={authMode === id ? "default" : "outline"}
                  aria-pressed={authMode === id}
                  onClick={() => setAuthMode(id)}
                >
                  {label}
                </Button>
              ))}
            </div>
          </div>

          {authMode === "apiKey" ? (
            <div className="grid grid-cols-2 gap-2">
              <div className="space-y-2">
                <Label htmlFor="mcp-key">API Key</Label>
                <Input
                  id="mcp-key"
                  type="password"
                  value={apiKey}
                  onChange={(e) => setApiKey(e.target.value)}
                />
              </div>
              <div className="space-y-2">
                <Label htmlFor="mcp-header">Header</Label>
                <Input
                  id="mcp-header"
                  value={headerName}
                  onChange={(e) => setHeaderName(e.target.value)}
                />
              </div>
            </div>
          ) : null}

          {authMode !== "oauth" && startSwitch}

          <Button className="w-full" disabled={busy || !spaceId || !mcpUrl.trim()} onClick={() => void importUrl()}>
            {busy
              ? "处理中…"
              : authMode === "oauth"
                ? "创建并授权"
                : "导入"}
          </Button>
        </div>
      ) : null}

      {mode === "vscode" ? (
        <div className="space-y-4">
          <div className="space-y-2">
            <div className="flex items-center justify-between gap-2">
              <Label htmlFor="mcp-json">粘贴 mcp.json</Label>
              <Button
                size="sm"
                variant="ghost"
                disabled={busy || !!vscodeJson.trim()}
                onClick={() => setVscodeJson(VSCODE_EXAMPLE)}
              >
                填入示例
              </Button>
            </div>
            <Textarea
              id="mcp-json"
              readOnly={busy}
              className="font-mono text-xs"
              rows={12}
              placeholder='{ "mcpServers": { ... } } 或 VS Code { "servers": { ... } }'
              value={vscodeJson}
              onChange={(e) => {
                setVscodeJson(e.target.value);
                setParsed(null);
              }}
            />
            <p className="text-xs text-muted-foreground">
              支持 Cursor / VS Code 格式
            </p>
          </div>

          {parsed?.length === 0 && <p role="status">未找到服务器，请检查配置。</p>}
          {parsed?.length ? (
            <div className="space-y-2">
              <Label>将导入</Label>
              {parsed.map((e) => (
                <label
                  key={e.key}
                  className="flex cursor-pointer items-start gap-2 border-b py-2"
                >
                  <Checkbox
                    className="mt-0.5"
                    checked={selectedKeys.has(e.key)}
                    onCheckedChange={(checked) => {
                      setSelectedKeys((prev) => {
                        const next = new Set(prev);
                        if (Boolean(checked)) next.add(e.key);
                        else next.delete(e.key);
                        return next;
                      });
                    }}
                  />
                  <div className="min-w-0 flex-1">
                    <div className="flex flex-wrap items-center gap-1">
                      <span className="text-sm font-medium">{e.name}</span>
                      <span className="text-xs text-muted-foreground">
                        {e.kind === "http"
                          ? "HTTP"
                          : e.packageManager === "pypi"
                            ? "uvx"
                            : "npx"}
                      </span>
                    </div>
                    <code className="mt-1 block whitespace-pre-wrap wrap-anywhere text-xs text-muted-foreground">
                      {e.kind === "http"
                        ? e.mcpUrl
                        : `${e.command} ${(e.args ?? []).join(" ")}`}
                    </code>
                  </div>
                </label>
              ))}
            </div>
          ) : null}

          {startSwitch}

          {parsed?.length ? (
            <Button
              className="w-full"
              disabled={busy || !spaceId || !selectedKeys.size}
              onClick={() => void importVscode()}
            >
              {busy ? "导入中…" : `确认导入（${selectedKeys.size}）`}
            </Button>
          ) : (
            <Button
              className="w-full"
              disabled={busy || !vscodeJson.trim()}
              onClick={() => void parseVscode()}
            >
              {busy ? "解析中…" : "预览配置"}
            </Button>
          )}
        </div>
      ) : null}

      {mode === "stdio" ? (
        <div className="space-y-4">
          <div className="space-y-2">
            <Label>包管理器</Label>
            <div className="flex gap-1">
              <Button
                size="sm"
                aria-pressed={stdioManager === "npm"}
                variant={stdioManager === "npm" ? "default" : "outline"}
                onClick={() => setStdioManager("npm")}
              >
                npm / npx
              </Button>
              <Button
                size="sm"
                aria-pressed={stdioManager === "pypi"}
                variant={stdioManager === "pypi" ? "default" : "outline"}
                onClick={() => setStdioManager("pypi")}
              >
                PyPI / uvx
              </Button>
            </div>
          </div>

          <div className="space-y-2">
            <Label htmlFor="mcp-package">{stdioManager === "pypi" ? "PyPI 包名" : "npm 包名"}</Label>
            <Input
              id="mcp-package"
              value={stdioPkg}
              onChange={(e) => updatePackage({ pkg: e.target.value })}
              placeholder={stdioManager === "pypi" ? "markitdown-mcp" : "@scope/package"}
            />
          </div>

          <div className="space-y-2">
            <Label htmlFor="mcp-args">额外参数（空格分隔，可选）</Label>
            <Input
              id="mcp-args"
              value={stdioExtraArgs}
              onChange={(e) => updatePackage({ args: e.target.value })}
              placeholder={stdioManager === "npm" ? "/data" : ""}
            />
          </div>

          <div className="space-y-2">
            <Label htmlFor="mcp-stdio-name">显示名称（可选）</Label>
            <Input
              id="mcp-stdio-name"
              value={stdioName}
              onChange={(e) => updatePackage({ name: e.target.value })}
              placeholder="自动取自包名"
            />
          </div>

          <div className="space-y-1 border-l pl-3">
            <div className="text-xs text-muted-foreground">将执行</div>
            <code className="text-xs">
              {stdioManager === "pypi"
                ? `uvx ${stdioPkg}${stdioExtraArgs.trim() ? ` ${stdioExtraArgs.trim()}` : ""}`
                : `npx -y ${stdioPkg}${stdioExtraArgs.trim() ? ` ${stdioExtraArgs.trim()}` : ""}`}
            </code>
          </div>

          {startSwitch}

          <Button className="w-full" disabled={busy || !spaceId || !stdioPkg.trim()} onClick={() => void importStdio()}>
            {busy ? "创建中…" : "创建 Stdio MCP"}
          </Button>
        </div>
      ) : null}
    </div>
  );
}
