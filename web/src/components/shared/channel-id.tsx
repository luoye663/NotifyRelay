import { useLocale, tr } from "@/i18n";
import { Copy } from "lucide-react";
import { toast } from "sonner";
import type { Channel } from "@/api/channels";
import { Button } from "@/components/ui/button";

export function ChannelID({
  channel,
  system = false,
}: {
  channel: Pick<Channel, "id" | "short_id" | "name">;
  system?: boolean;
}) {
  useLocale();
  const short = !system && channel.short_id;
  const value = short || channel.id;
  const label = short ? tr("common.shortId") : tr("common.systemId");

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      toast.success(tr("common.copied", { value1: label }));
    } catch {
      toast.error(tr("common.clipboardUnavailableSelectAndCopyThe"));
    }
  };

  return (
    <span className="flex min-w-0 items-center gap-1 text-caption text-muted-foreground">
      <span className="shrink-0">{label}</span>
      <code title={value} className="min-w-0 break-all select-all">
        {value}
      </code>
      <Button
        type="button"
        variant="ghost"
        size="icon-sm"
        className="size-6 shrink-0"
        aria-label={tr("common.copyFor", {
          value1: channel.name,
          value2: label,
        })}
        title={tr("common.copy", { value1: label })}
        onClick={() => void copy()}
      >
        <Copy />
      </Button>
    </span>
  );
}
