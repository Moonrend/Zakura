import labels from "../../../server/internal/runtime/builtin_labels.json";

export function builtinToolLabel(name: unknown): string | undefined {
  if (typeof name !== "string") return undefined;
  const key = name.replace(/^re_/, "");
  return Object.hasOwn(labels, key) ? labels[key as keyof typeof labels] : undefined;
}
