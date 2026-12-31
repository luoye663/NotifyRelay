import { useLocale, tr } from "@/i18n";
import type { ProviderDefinition } from "@/api/providers";

const providerCategories = () =>
  [
    ["push", tr("common.personalAndDevicePush")],
    ["chat", tr("common.teamCollaboration")],
    ["general", tr("common.emailAndGeneral")],
    ["other", tr("common.other")],
  ] as const;

export function ProviderOptions({
  providers,
}: {
  providers: Pick<ProviderDefinition, "type" | "display_name" | "category">[];
}) {
  useLocale();
  const categories = providerCategories();
  return categories.map(([category, label]) => {
    const items = providers.filter(({ category: value }) =>
      category === "other"
        ? !categories.some(([key]) => key !== "other" && key === value)
        : value === category,
    );
    if (!items.length) return null;
    return (
      <optgroup key={category} label={label}>
        {items.map((item) => (
          <option key={item.type} value={item.type}>
            {item.display_name}
          </option>
        ))}
      </optgroup>
    );
  });
}
