import { useMemo } from "react";
import type { ProviderDefinition } from "@/api/providers";
import type { MessageTemplate } from "@/api/templates";
import { tr, translatedOr, useLocale } from "./index";

// 按稳定的通道和字段标识翻译展示属性。新增字段沿用 API 原文，选项值与默认配置保持不变。
export function localizeProvider(
  provider: ProviderDefinition,
  locale: string,
): ProviderDefinition {
  const prefix = "provider." + provider.type;
  const label = (key: string, value: string) =>
    translatedOr(prefix + "." + key, value, undefined, locale);
  return {
    ...provider,
    display_name: label("display_name", provider.display_name),
    description: label("description", provider.description),
    form: {
      ...provider.form,
      sections: (provider.form?.sections ?? []).map((section) => ({
        ...section,
        title: label(section.key + ".title", section.title),
        description:
          section.description &&
          label(section.key + ".description", section.description),
        fields: (section.fields ?? []).map((field) => {
          const path = section.key + "." + field.key + ".";
          return {
            ...field,
            label: label(path + "label", field.label),
            help: field.help && label(path + "help", field.help),
            placeholder:
              field.placeholder &&
              label(path + "placeholder", field.placeholder),
            options: field.options?.map((option) => ({
              ...option,
              label: label(
                path + "option." + String(option.value) + ".label",
                option.label,
              ),
            })),
          };
        }),
      })),
    },
  };
}
export function useProviders(items: ProviderDefinition[]) {
  const locale = useLocale();
  return useMemo(
    () => items.map((p) => localizeProvider(p, locale)),
    [items, locale],
  );
}
export function useTemplates(items: MessageTemplate[]) {
  const locale = useLocale();
  return useMemo(
    () =>
      items.map((t) =>
        t.is_builtin
          ? { ...t, name: translatedOr(t.id, t.name, undefined, locale) }
          : t,
      ),
    [items, locale],
  );
}

export function groupLabel(group: { id: string; name: string }) {
  return group.id === "default" && group.name === "Default group"
    ? tr("common.defaultGroup")
    : group.name;
}
