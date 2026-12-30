"use client";

import { useState } from "react";
import { Check, Copy } from "lucide-react";
import { useTheme } from "next-themes";
import { bundledLanguages } from "shiki/langs";
import MarkdownRender, {
  CodeBlockNode,
  resolveLanguageId,
  setCustomComponents,
  type CodeBlockNodeProps,
  type CodeBlockOptions,
  type CodeBlockThemes,
} from "markstream-react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import { ensureMarkstream } from "./markstream-setup";

ensureMarkstream();

const DARK_THEME = "github-dark-dimmed";
const LIGHT_THEME = "github-light";
/** [dark, light]：stream-diffs 预加载的主题对 */
const CODE_THEMES: CodeBlockThemes = [DARK_THEME, LIGHT_THEME];

/**
 * 流式占位 pre 与 stream-diffs 高亮层共用这套排版，换层时高度不变。
 * 必须是模块级常量：引用变化会让 CodeBlockNode 重建高亮层。
 */
const CODE_BLOCK_OPTIONS: CodeBlockOptions = {
  fontSize: 13,
  lineHeight: 21,
  fontFamily: "var(--font-mono)",
  padding: 12,
  tabSize: 2,
  maxHeight: 448,
  overflow: "scroll",
  disableLineNumbers: true,
  lineHoverHighlight: "disabled",
  // 含 <<<<<<< 标记的代码不变成可点「接受/拒绝」的合并冲突视图（pierre-diffs.js 也没导出它）
  mergeConflict: false,
  // 高亮层在 shadow DOM 里：去掉主题底色，行内边距与 globals.css 里占位 pre 的 16px 对齐
  unsafeCSS: "[data-file] { --diffs-bg: transparent; } [data-line] { padding-inline: 16px; }",
};

type ChatCodeBlockProps = Pick<CodeBlockNodeProps, "node" | "isDark" | "loading" | "stream">;

function CodeCopyButton({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  if (!text) return null;
  return (
    <Button
      type="button"
      size="icon-compact"
      variant="ghost"
      className="absolute top-1.5 right-1.5 z-10"
      aria-label={copied ? "已复制" : "复制"}
      onClick={() => {
        void navigator.clipboard.writeText(text).then(() => {
          setCopied(true);
          setTimeout(() => setCopied(false), 1500);
        });
      }}
    >
      {copied ? <Check /> : <Copy />}
    </Button>
  );
}

/** 高亮层不查语法也认识的语言（stream-diffs 把 text/txt/plain/plaintext 归成 text） */
const BUILTIN_LANGS = new Set(["", "text", "txt", "plain", "plaintext", "ansi"]);

/**
 * 高亮层只认 Shiki 自带的语法（含别名）；其它名字（d2、自造的 `env` 等）会让它打 console.error
 * 后退回纯文本，这里提前换成 plaintext。名字按 markstream 交给高亮层前的同一套规则归一化。
 */
function highlightLanguage(language: string): string {
  const id = resolveLanguageId(language);
  return BUILTIN_LANGS.has(id) || Object.hasOwn(bundledLanguages, id) ? language : "plaintext";
}

/**
 * 交给 CodeBlockNode 前统一代码块：
 * - diff 围栏按 `diff` 语法整段高亮，与普通代码块同一表面（不用 stream-diffs 的 FileDiff：
 *   它的流式占位只有改后代码，换层时会多出删除行）
 * - 去掉围栏内容末尾的换行：高亮层会为它多画一行空行，占位 pre 不会
 */
function toDisplayNode(node: CodeBlockNodeProps["node"]): CodeBlockNodeProps["node"] {
  const code = (node.diff ? node.raw : node.code).replace(/\r?\n$/, "");
  const language = node.diff ? "diff" : highlightLanguage(node.language);
  return { type: "code_block", language, code, raw: node.raw, loading: node.loading };
}

/**
 * stream-diffs 高亮；无顶栏/语言标签，角上一个复制按钮。
 * 生成中与完成后是同一个 CodeBlockNode：先显示同排版的 pre，高亮层就绪后原位替换。
 */
function ChatCodeBlock({ node: source, isDark, loading, stream }: ChatCodeBlockProps) {
  const node = toDisplayNode(source);
  return (
    // 围栏上写的原始语言名（内层 pre 的 data-language 可能已被换成 plaintext）
    <div className="chat-md-code relative my-[0.6em] w-full" data-language={source.diff ? "diff" : source.language || undefined}>
      <CodeBlockNode
        node={node}
        isDark={isDark}
        // mermaid / d2 / infographic 走 special 渲染路径，不带 loading
        loading={loading ?? Boolean(node.loading)}
        stream={stream !== false}
        darkTheme={DARK_THEME}
        lightTheme={LIGHT_THEME}
        themes={CODE_THEMES}
        codeBlockOptions={CODE_BLOCK_OPTIONS}
        showHeader={false}
        showCopyButton={false}
        showExpandButton={false}
        showCollapseButton={false}
        showFontSizeButtons={false}
        showPreviewButton={false}
        showTooltips={false}
        showLineNumbers={false}
        isShowPreview={false}
        enableFontSizeControl={false}
      />
      <CodeCopyButton text={node.code} />
    </div>
  );
}

let codeRegistered = false;
function ensureCodeBlock() {
  if (codeRegistered) return;
  codeRegistered = true;
  // 图表不渲染（peer 在 vite.config.ts 里指向空模块）：mermaid / d2 / infographic 围栏按普通代码块显示
  setCustomComponents("chat-md", {
    code_block: ChatCodeBlock,
    mermaid: ChatCodeBlock,
    d2: ChatCodeBlock,
    infographic: ChatCodeBlock,
  });
}
ensureCodeBlock();

export type ChatMarkdownVariant = "chat" | "compact" | "muted";

const VARIANT_CLASS: Record<ChatMarkdownVariant, string> = {
  chat: "chat-md chat-md--chat",
  compact: "chat-md chat-md--compact",
  muted: "chat-md chat-md--muted",
};

/**
 * 聊天区 Markdown（markstream）：
 * - 公式：内置 KaTeX 节点
 * - 代码：stream-diffs（Shiki）渲染，无顶栏，角上复制
 */
export function ChatMarkdown({
  content,
  final = true,
  fade = false,
  variant = "chat",
  className,
}: {
  content: string;
  final?: boolean;
  fade?: boolean;
  variant?: ChatMarkdownVariant;
  className?: string;
}) {
  const { resolvedTheme } = useTheme();
  const isDark = resolvedTheme === "dark";

  if (!content) return null;

  return (
    <div className={cn(VARIANT_CLASS[variant], className)}>
      <MarkdownRender
        content={content}
        final={final}
        fade={fade}
        customId="chat-md"
        isDark={isDark}
        htmlPolicy="safe"
        themes={CODE_THEMES}
        codeBlockDarkTheme={DARK_THEME}
        codeBlockLightTheme={LIGHT_THEME}
        deferNodesUntilVisible={false}
        viewportPriority={false}
      />
    </div>
  );
}
