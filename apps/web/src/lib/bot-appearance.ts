export const BOT_COLORS = [
  "#ffad12",
  "#228aff",
  "#ff7016",
  "#92aeab",
  "#b09adb",
] as const;

export const BOT_COLOR_PRESETS = [
  { id: "amber", label: "琥珀黄", value: "#ffad12" },
  { id: "blue", label: "晴空蓝", value: "#228aff" },
  { id: "orange", label: "活力橙", value: "#ff7016" },
  { id: "teal", label: "青雾绿", value: "#92aeab" },
  { id: "lavender", label: "薰衣紫", value: "#b09adb" },
  { id: "emerald", label: "翡翠绿", value: "#00c972" },
  { id: "cyan", label: "青碧色", value: "#1cc3b0" },
  { id: "coral", label: "珊瑚红", value: "#ff3e51" },
  { id: "berry", label: "莓果粉", value: "#ff5eb1" },
  { id: "violet", label: "电光紫", value: "#8b5cf6" },
  { id: "brown", label: "暖棕咖", value: "#a27952" },
  { id: "graphite", label: "石墨黑", value: "#262626" },
] as const;

export const BOT_SHAPE_PRESETS = [
  { id: "blob", label: "水滴" },
  { id: "squircle", label: "方圆" },
  { id: "pebble", label: "鹅卵石" },
  { id: "hex", label: "六边形" },
  { id: "gem", label: "宝石" },
  { id: "crystal", label: "晶石" },
  { id: "shield", label: "护盾" },
  { id: "cloud", label: "云朵" },
  { id: "teardrop", label: "露珠" },
  { id: "leaf", label: "嫩叶" },
  { id: "capsule", label: "胶囊" },
  { id: "dome", label: "穹顶" },
] as const;

export type BotShapeId = (typeof BOT_SHAPE_PRESETS)[number]["id"];

const CHARACTER_SHAPES = new Set([
  "blob",
  "pebble",
  "bean",
  "egg",
  "squircle",
  "tablet",
  "capsule",
  "cylinder",
  "hex",
  "gem",
  "crystal",
  "wedge",
  "shield",
  "dome",
  "arch",
  "cloud",
  "teardrop",
  "leaf",
]);

export function normalizeBotShape(shape?: string | null): string {
  if (!shape) return "blob";
  const normalized = shape.trim().toLowerCase();
  if (normalized === "hexagon") return "hex";
  return CHARACTER_SHAPES.has(normalized) ? normalized : "blob";
}

const NAMED_BOT_COLORS: Record<string, string> = {
  yellow: "#ffad12",
  amber: "#ffad12",
  blue: "#228aff",
  orange: "#ff7016",
  cyan: "#1cc3b0",
  teal: "#92aeab",
  green: "#00c972",
  emerald: "#00c972",
  violet: "#b09adb",
  purple: "#b09adb",
  lavender: "#b09adb",
  magenta: "#ff5eb1",
  berry: "#ff5eb1",
  red: "#ff3e51",
  coral: "#ff3e51",
  brown: "#a27952",
  gray: "#959595",
  graphite: "#262626",
  black: "#171717",
};

export function resolveBotColor(name: string, color?: string | null): string {
  const trimmed = color?.trim();
  if (trimmed) {
    return NAMED_BOT_COLORS[trimmed.toLowerCase()] ?? trimmed;
  }
  const key = name.trim() || "Bot";
  const index = Array.from(key).reduce(
    (n, ch) => (n * 31 + ch.codePointAt(0)!) >>> 0,
    0,
  );
  return BOT_COLORS[index % BOT_COLORS.length]!;
}

export function resolveBotEyeColor(bgColor: string): string {
  const hex = bgColor.trim().replace(/^#/, "");
  if (/^[0-9a-fA-F]{3}$/.test(hex) || /^[0-9a-fA-F]{6}$/.test(hex)) {
    const full =
      hex.length === 3
        ? hex
            .split("")
            .map((c) => c + c)
            .join("")
        : hex;
    const r = parseInt(full.slice(0, 2), 16) / 255;
    const g = parseInt(full.slice(2, 4), 16) / 255;
    const b = parseInt(full.slice(4, 6), 16) / 255;
    const toLin = (c: number) =>
      c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    const lum = 0.2126 * toLin(r) + 0.7152 * toLin(g) + 0.0722 * toLin(b);
    if (lum < 0.14) return "#f5f5f5";
  }
  return "#171717";
}
