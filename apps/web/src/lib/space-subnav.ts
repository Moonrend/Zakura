export const SPACE_SUBNAV = [
  { href: "plugins", label: "插件" },
  { href: "models", label: "模型" },
  { href: "computer", label: "工作区" },
  { href: "agents", label: "ACP 代理" },
  { href: "approvals", label: "审批" },
  { href: "connect", label: "接入" },
] as const;

export type SpaceSubnavHref = (typeof SPACE_SUBNAV)[number]["href"];
