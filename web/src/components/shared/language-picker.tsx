import { Languages } from "lucide-react";
import { setLanguage, tr, useLanguageMode, useLocale } from "@/i18n";
import type { LanguageMode } from "@/i18n/locale";

export function LanguagePicker() {
  useLocale();
  const mode = useLanguageMode();
  return (
    <label
      title={tr("common.language")}
      className="relative inline-flex size-8 shrink-0 items-center justify-center rounded-md hover:bg-accent focus-within:ring-2 focus-within:ring-ring"
    >
      <Languages className="size-4" aria-hidden />
      <select
        className="absolute inset-0 size-full cursor-pointer opacity-0"
        aria-label={tr("common.language")}
        value={mode}
        onChange={(e) => setLanguage(e.target.value as LanguageMode)}
      >
        <option value="auto">{tr("common.auto")}</option>
        <option lang="zh-CN" value="zh-CN">
          简体中文
        </option>
        <option lang="en" value="en">
          English
        </option>
      </select>
    </label>
  );
}
