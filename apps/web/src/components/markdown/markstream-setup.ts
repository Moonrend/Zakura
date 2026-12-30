"use client";

/**
 * markstream 客户端启动（聊天流式用根入口 `markstream-react`）。
 * 代码块高亮运行时 `stream-diffs` 由 CodeBlockNode 按需动态加载，这里不引入。
 */
import "markstream-react/index.css";
import "katex/dist/katex.min.css";
import "katex/contrib/mhchem";
import katex from "katex";

void katex.version;

let booted = false;

/** 幂等：在首个 ChatMarkdown 挂载前调用即可 */
export function ensureMarkstream() {
  if (booted) return;
  booted = true;
}
