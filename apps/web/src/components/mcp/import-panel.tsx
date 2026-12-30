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
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { CodeBlock } from "@/components/ui/code-block";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Select, SelectContent, SelectItem, SelectTrigger } from "@/components/ui/select";
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";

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

const MODE_ITEMS: Array<[Mode, string]> = [
  ["url", "URL"],
  ["vscode", "mcp.json（Cursor / VS Code）"],
  ["stdio", "npm / uvx 包"],
];

const AUTH_ITEMS: Array<[AuthMode, string]> = [
  ["none", "无需认证"],
  ["apiKey", "API Key"],
  ["oauth", "OAuth 2.1 注册"],
];

function Advanced({ children }: { children: React.ReactNode }) {
  return (
    <Accordion type="single" collapsible className="-mx-3 w-auto max-w-none">
      <AccordionItem value="advanced" highlight="trigger">
        <AccordionTrigger>高级</AccordionTrigger>
        <AccordionContent>
          <div className="flex flex-col gap-4 pt-2 text-foreground">{children}</div>
        </AccordionContent>
      </AccordionItem>
    </Accordion>
  );
}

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
  const [error, setError] = useState<string | null>(null);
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
    setError(null);
    if (!mcpUrl.trim()) {
      setError("请填写 MCP URL");
      return;
    }
    const saasErr = validateSaaSEndpointUrl(mcpUrl.trim(), isSaaS);
    if (saasErr) {
      setError(saasErr);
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
        setError(res.oauth?.error || "OAuth 启动失败");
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
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function parseVscode() {
    setError(null);
    setBusy(true);
    try {
      const res = await api<{ entries: ParsedEntry[] }>("/api/mcp/parse-vscode", {
        method: "POST",
        json: { config: vscodeJson },
      });
      setParsed(res.entries);
      setSelectedKeys(new Set(res.entries.map((e) => e.key)));
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      setParsed(null);
    } finally {
      setBusy(false);
    }
  }

  async function importVscode() {
    setError(null);
    if (!parsed?.length) {
      return;
    }
    const keys = [...selectedKeys];
    if (!keys.length) {
      setError("请至少选择一个服务器");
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
        setError(`${unsafeEntry.name}：SaaS 模式禁止连接本地或内网地址`);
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
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  async function importStdio() {
    setError(null);
    const pkg = stdioPkg.trim();
    if (!pkg) {
      setError("请填写包名");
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
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setBusy(false);
    }
  }

  const startSwitch = (
    <Field>
      <Switch label="导入后启动" checked={startAfter} onToggle={() => setStartAfter(!startAfter)} className="px-0" />
    </Field>
  );

  const errorText = error ? (
    <p role="alert" className="text-body whitespace-pre-wrap wrap-anywhere text-destructive">{error}</p>
  ) : null;

  const stdioCommand = stdioManager === "pypi"
    ? `uvx ${stdioPkg}${stdioExtraArgs.trim() ? ` ${stdioExtraArgs.trim()}` : ""}`
    : `npx -y ${stdioPkg}${stdioExtraArgs.trim() ? ` ${stdioExtraArgs.trim()}` : ""}`;

  return (
    <div className="flex min-w-0 flex-col gap-6">
      <div className="flex min-w-0 flex-col gap-4">
        <Field>
          <FieldLabel htmlFor="mcp-owner-space">所属空间</FieldLabel>
          <Select
            value={spaceId}
            onValueChange={(value) => setSpaceId(value)}
            disabled={busy || !spaceItems.length}
          >
            <SelectTrigger
              id="mcp-owner-space"
              className="w-full"
              placeholder={spaces || spaceError ? "选择空间" : "正在加载空间…"}
            />
            <SelectContent>
              {spaceItems.map((space, i) => (
                <SelectItem key={space.value} index={i} value={space.value}>
                  {space.label}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {spaceError ? (
            <div role="alert" className="flex flex-wrap items-center gap-x-4 gap-y-2 text-body">
              <span className="min-w-0 text-destructive wrap-anywhere">无法加载空间。{spaceError}</span>
              <Button variant="secondary" size="compact" onClick={() => setRetry((count) => count + 1)}>重试</Button>
            </div>
          ) : spaces?.length === 0 ? (
            <FieldDescription role="status">没有可用空间，请联系管理员。</FieldDescription>
          ) : mode !== "url" ? (
            <FieldDescription>Stdio 服务在所属空间的服务器上运行，不随聊天电脑切换。</FieldDescription>
          ) : null}
        </Field>

        <Field>
          <FieldLabel htmlFor="mcp-import-mode">来源</FieldLabel>
          <Select
            value={mode}
            onValueChange={(value) => {
              setMode(value as Mode);
              setError(null);
            }}
          >
            <SelectTrigger id="mcp-import-mode" className="w-full" />
            <SelectContent>
              {MODE_ITEMS.map(([id, label], i) => (
                <SelectItem key={id} index={i} value={id}>{label}</SelectItem>
              ))}
            </SelectContent>
          </Select>
        </Field>
      </div>

      {mode === "url" ? (
        <div className="flex min-w-0 flex-col gap-4">
          <Field>
            <FieldLabel htmlFor="mcp-url">MCP URL</FieldLabel>
            <Input
              id="mcp-url"
              required
              type="url"
              placeholder="https://api.example.com/mcp"
              value={mcpUrl}
              onChange={(e) => setMcpUrl(e.target.value)}
            />
          </Field>

          <Field>
            <FieldLabel htmlFor="mcp-auth">认证方式</FieldLabel>
            <Select value={authMode} onValueChange={(value) => setAuthMode(value as AuthMode)}>
              <SelectTrigger id="mcp-auth" className="w-full" />
              <SelectContent>
                {AUTH_ITEMS.map(([id, label], i) => (
                  <SelectItem key={id} index={i} value={id}>{label}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>

          {authMode === "apiKey" ? (
            <Field>
              <FieldLabel htmlFor="mcp-key">API Key</FieldLabel>
              <Input
                id="mcp-key"
                type="password"
                autoComplete="off"
                value={apiKey}
                onChange={(e) => setApiKey(e.target.value)}
              />
            </Field>
          ) : null}

          <Advanced>
            <Field>
              <FieldLabel htmlFor="mcp-name">显示名称</FieldLabel>
              <Input
                id="mcp-name"
                placeholder={autoName || "自动取自域名"}
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
              />
            </Field>
            {authMode === "apiKey" ? (
              <Field>
                <FieldLabel htmlFor="mcp-header">请求头</FieldLabel>
                <Input
                  id="mcp-header"
                  value={headerName}
                  onChange={(e) => setHeaderName(e.target.value)}
                />
              </Field>
            ) : null}
            {authMode !== "oauth" && startSwitch}
          </Advanced>

          <div className="flex flex-col items-start gap-2">
            <Button loading={busy} disabled={!spaceId || !mcpUrl.trim()} onClick={() => void importUrl()}>
              {authMode === "oauth" ? "创建并授权" : "导入"}
            </Button>
            {errorText}
          </div>
        </div>
      ) : null}

      {mode === "vscode" ? (
        <div className="flex min-w-0 flex-col gap-4">
          <Field>
            <div className="flex items-center justify-between gap-2">
              <FieldLabel htmlFor="mcp-json">粘贴 mcp.json</FieldLabel>
              <Button
                size="compact"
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
              className="font-mono"
              rows={12}
              spellCheck={false}
              placeholder='{ "mcpServers": { ... } } 或 VS Code { "servers": { ... } }'
              value={vscodeJson}
              onChange={(e) => {
                setVscodeJson(e.target.value);
                setParsed(null);
              }}
            />
            <FieldDescription>支持 Cursor / VS Code 格式。</FieldDescription>
          </Field>

          {parsed?.length === 0 && <p role="status" className="text-body text-muted-foreground">未找到服务器，请检查配置。</p>}
          {parsed?.length ? (
            <fieldset className="m-0 flex min-w-0 flex-col gap-2 border-0 p-0">
              <legend className="mb-2 text-body text-muted-foreground">将导入</legend>
              <div className="flex min-w-0 flex-col rounded-xl border border-border bg-card px-3">
                {parsed.map((e) => (
                  <label
                    key={e.key}
                    className="flex min-w-0 cursor-pointer items-start gap-3 py-3 [&:not(:first-child)]:border-t [&:not(:first-child)]:border-border"
                  >
                    <Checkbox
                      className="mt-0.5"
                      checked={selectedKeys.has(e.key)}
                      onCheckedChange={(checked) => {
                        setSelectedKeys((prev) => {
                          const next = new Set(prev);
                          if (checked) next.add(e.key);
                          else next.delete(e.key);
                          return next;
                        });
                      }}
                    />
                    <span className="min-w-0 flex-1">
                      <span className="flex flex-wrap items-baseline gap-x-2">
                        <span className="text-body font-medium">{e.name}</span>
                        <span className="text-caption text-muted-foreground">
                          {e.kind === "http"
                            ? "HTTP"
                            : e.packageManager === "pypi"
                              ? "uvx"
                              : "npx"}
                        </span>
                      </span>
                      <code className="block font-mono text-caption whitespace-pre-wrap wrap-anywhere text-muted-foreground">
                        {e.kind === "http"
                          ? e.mcpUrl
                          : `${e.command} ${(e.args ?? []).join(" ")}`}
                      </code>
                    </span>
                  </label>
                ))}
              </div>
            </fieldset>
          ) : null}

          <Advanced>{startSwitch}</Advanced>

          <div className="flex flex-col items-start gap-2">
            {parsed?.length ? (
              <Button
                loading={busy}
                disabled={!spaceId || !selectedKeys.size}
                onClick={() => void importVscode()}
              >
                {`导入 ${selectedKeys.size} 个`}
              </Button>
            ) : (
              <Button
                loading={busy}
                disabled={!vscodeJson.trim()}
                onClick={() => void parseVscode()}
              >
                预览
              </Button>
            )}
            {errorText}
          </div>
        </div>
      ) : null}

      {mode === "stdio" ? (
        <div className="flex min-w-0 flex-col gap-4">
          <Field>
            <FieldLabel htmlFor="mcp-manager">包管理器</FieldLabel>
            <Select value={stdioManager} onValueChange={(value) => setStdioManager(value as "npm" | "pypi")}>
              <SelectTrigger id="mcp-manager" className="w-full" />
              <SelectContent>
                <SelectItem index={0} value="npm">npm / npx</SelectItem>
                <SelectItem index={1} value="pypi">PyPI / uvx</SelectItem>
              </SelectContent>
            </Select>
          </Field>

          <Field>
            <FieldLabel htmlFor="mcp-package">{stdioManager === "pypi" ? "PyPI 包名" : "npm 包名"}</FieldLabel>
            <Input
              id="mcp-package"
              value={stdioPkg}
              onChange={(e) => updatePackage({ pkg: e.target.value })}
              placeholder={stdioManager === "pypi" ? "markitdown-mcp" : "@scope/package"}
            />
          </Field>

          <Advanced>
            <Field>
              <FieldLabel htmlFor="mcp-args">额外参数</FieldLabel>
              <Input
                id="mcp-args"
                value={stdioExtraArgs}
                onChange={(e) => updatePackage({ args: e.target.value })}
                placeholder={stdioManager === "npm" ? "/data" : ""}
              />
              <FieldDescription>用空格分隔。</FieldDescription>
            </Field>
            <Field>
              <FieldLabel htmlFor="mcp-stdio-name">显示名称</FieldLabel>
              <Input
                id="mcp-stdio-name"
                value={stdioName}
                onChange={(e) => updatePackage({ name: e.target.value })}
                placeholder="自动取自包名"
              />
            </Field>
            {startSwitch}
          </Advanced>

          <CodeBlock code={stdioCommand} title="将执行" wrap />

          <div className="flex flex-col items-start gap-2">
            <Button loading={busy} disabled={!spaceId || !stdioPkg.trim()} onClick={() => void importStdio()}>
              创建
            </Button>
            {errorText}
          </div>
        </div>
      ) : null}
    </div>
  );
}
