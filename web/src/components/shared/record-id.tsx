import { useLocale, tr } from "@/i18n";
import { Copy } from "lucide-react";
import { toast } from "sonner";

export function RecordID({
  value,
  label = "ID",
  compact = false,
}: {
  value: string;
  label?: string;
  compact?: boolean;
}) {
  useLocale();
  if (!value) return <>-</>;
  return (
    <span className="inline-flex max-w-full items-center gap-1 align-middle text-xs">
      <code title={value} className="min-w-0 wrap-anywhere select-all">
        {compact && value.length > 15
          ? value.slice(0, 5) + "…" + value.slice(-6)
          : value}
      </code>
      <button
        type="button"
        title={tr("common.copyLabel", { label })}
        aria-label={tr("common.copyLabel", { label })}
        className="inline-flex size-6 shrink-0 cursor-pointer items-center justify-center rounded text-muted-foreground hover:bg-accent"
        onClick={async (e) => {
          e.stopPropagation();
          try {
            await navigator.clipboard.writeText(value);
            toast.success(label + tr("common.copied2"));
          } catch {
            toast.error(tr("common.clipboardUnavailableCopyManuallyFromThe"));
          }
        }}
      >
        <Copy className="size-3.5" />
      </button>
    </span>
  );
}

export function ShortID({ value }: { value: string }) {
  return (
    <code title={value} aria-label={value}>
      {value.length > 15 ? value.slice(0, 5) + "…" + value.slice(-6) : value}
    </code>
  );
}
