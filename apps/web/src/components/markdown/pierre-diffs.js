/**
 * `@pierre/diffs` 的精简入口（vite.config.ts 把 `@pierre/diffs` 指到这里）。
 * stream-diffs 用 `await import("@pierre/diffs")` 再读 `mod.X`，打包器没法摇树，整包约 194 KB gzip。
 * 聊天代码块只走单文件高亮（diff 围栏在 chat-markdown.tsx 里转成普通代码块，合并冲突视图已关），
 * 所以只导出这条路径用到的符号。stream-diffs 升级后若用到别的导出，`mod.X` 为 undefined，
 * markstream 会退回到无高亮的 pre，不会白屏；届时在这里补导出即可。
 */
export { File } from "pierre-diffs-dist/components/File.js";
export { canUseWASM } from "pierre-diffs-dist/utils/canUseWASM.js";
export { getSharedHighlighter } from "pierre-diffs-dist/highlighter/shared_highlighter.js";
