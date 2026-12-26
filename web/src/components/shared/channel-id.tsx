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
  const short = !system && channel.short_id;
  const value = short || channel.id;
  const label = short ? "短 ID" : "系统 ID";

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(value);
      toast.success(`${label} 已复制`);
    } catch {
      toast.error("剪贴板不可用，请选中 ID 手动复制");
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
        aria-label={`复制 ${channel.name} 的${label}`}
        title={`复制${label}`}
        onClick={() => void copy()}
      >
        <Copy />
      </Button>
    </span>
  );
}
