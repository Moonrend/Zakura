export const SPACE_SUBNAV = [
  { href: "computer", label: "工作区" },
  { href: "mcp", label: "工具" },
  { href: "skills", label: "技能" },
  { href: "approvals", label: "审批" },
  { href: "connect", label: "接入" },
] as const;

export type SpaceSubnavHref = (typeof SPACE_SUBNAV)[number]["href"];
