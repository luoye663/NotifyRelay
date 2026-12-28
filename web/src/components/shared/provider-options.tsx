import type { ProviderDefinition } from "@/api/providers";

const categories = [
  ["push", "个人与设备推送"],
  ["chat", "团队协作"],
  ["general", "邮件与通用"],
  ["other", "其他"],
] as const;

export function ProviderOptions({
  providers,
}: {
  providers: Pick<ProviderDefinition, "type" | "display_name" | "category">[];
}) {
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
