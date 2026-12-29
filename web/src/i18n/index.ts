import { createInstance } from "i18next";
import { initReactI18next, useTranslation } from "react-i18next";
import { useSyncExternalStore } from "react";
import diagnostics from "./diagnostics.zh-CN.json";
import en from "./en.json";
import zh from "./zh-CN.json";
import { resolveLanguage, type LanguageMode } from "./locale";

const storageKey = "notifyrelay.language";
function readMode(): LanguageMode {
  try {
    const value = localStorage.getItem(storageKey);
    if (value === "zh-CN" || value === "en") return value;
  } catch {
    // 禁用本地存储时仍允许在本页切换。
  }
  return "auto";
}

let mode = readMode();
function resolve() {
  const browser = globalThis.navigator;
  return resolveLanguage(
    mode,
    browser?.languages?.length
      ? browser.languages
      : [browser?.language ?? "en"],
  );
}
const i18n = createInstance();
void i18n.use(initReactI18next).init({
  resources: { en: { translation: en }, "zh-CN": { translation: zh } },
  lng: resolve(),
  fallbackLng: "en",
  load: "currentOnly",
  initAsync: false,
  showSupportNotice: false,
  keySeparator: false,
  nsSeparator: false,
  interpolation: { escapeValue: false },
});
export const language = () => i18n.language;
export function useLocale() {
  return useTranslation().i18n.language;
}
export function tr(key: string, params?: Record<string, unknown>): string {
  return i18n.t(key, {
    replace: params,
    count: typeof params?.count === "number" ? params.count : undefined,
  });
}
// 旧节点和持久化的更新记录只提供文本。仅在诊断字段中匹配已知系统提示，未知内容原样展示。
export function diagnosticText(message: string) {
  return language() === "zh-CN" && Object.hasOwn(diagnostics, message)
    ? diagnostics[message as keyof typeof diagnostics]
    : message;
}

export function translatedOr(
  key: string,
  fallback: string,
  params?: Record<string, unknown>,
  locale = language(),
) {
  return Object.hasOwn(en, key)
    ? i18n.t(key, { lng: locale, replace: params })
    : fallback;
}

// 同一组件可保留日期格式器，切换语言后才重新创建 Intl 实例。
export function dateFormat(options: Intl.DateTimeFormatOptions) {
  let locale = language();
  let formatter = new Intl.DateTimeFormat(locale, options);
  return {
    format(value: Date | number) {
      if (locale !== language()) {
        locale = language();
        formatter = new Intl.DateTimeFormat(locale, options);
      }
      return formatter.format(value);
    },
  };
}

const listeners = new Set<() => void>();
function subscribe(fn: () => void) {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}
export function useLanguageMode() {
  return useSyncExternalStore(subscribe, () => mode);
}

function apply(next: LanguageMode) {
  mode = next;
  const locale = resolve();
  if (language() !== locale) void i18n.changeLanguage(locale);
  document.documentElement.lang = locale;
  const meta = document.querySelector<HTMLMetaElement>(
    'meta[name="description"]',
  );
  if (meta)
    meta.content =
      "NotifyRelay " + tr("auth.selfHostedNotificationRoutingAndDelivery");
  // 手动选择与自动模式可能解析到同一语言，选择器仍需同步。
  for (const listener of listeners) listener();
}

export function setLanguage(mode: LanguageMode) {
  try {
    localStorage.setItem(storageKey, mode);
  } catch {
    // 本页继续使用用户选择。
  }
  apply(mode);
}

if (typeof window !== "undefined") {
  apply(mode);
  window.addEventListener("languagechange", () => {
    if (mode === "auto") apply(mode);
  });
  window.addEventListener("storage", (event) => {
    if (event.key === storageKey || event.key === null) apply(readMode());
  });
}
