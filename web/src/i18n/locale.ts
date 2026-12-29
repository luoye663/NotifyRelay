export type LanguageMode = "auto" | "zh-CN" | "en";

export function resolveLanguage(mode: unknown, preferences: readonly string[]) {
  if (mode === "zh-CN" || mode === "en") return mode;
  for (const tag of preferences) {
    const base = tag.toLowerCase().split(/[-_]/)[0];
    if (base === "zh") return "zh-CN";
    if (base === "en") return "en";
  }
  return "en";
}
