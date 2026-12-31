import type { ReactNode } from "react";
import { Server } from "lucide-react";
import type { AgentGroup } from "@/api/agents";
import type { Channel } from "@/api/channels";
import { CardHeader, CardTitle } from "@/components/ui/card";
import { tr, useLocale } from "@/i18n";
import { groupLabel } from "@/i18n/metadata";
import { LinkedChannelsDialog } from "./linked-channels-dialog";

export function GroupHeader({
  group,
  nodeCount,
  channels,
  children,
}: {
  group: AgentGroup;
  nodeCount: number;
  channels: Channel[];
  children: ReactNode;
}) {
  useLocale();
  const name = groupLabel(group);
  const strategy =
    group.strategy === "latency"
      ? tr("agents.preferLatency")
      : tr("agents.preferCapacity");
  return (
    <CardHeader className="flex-row flex-wrap items-center justify-between gap-x-3 px-4 py-3 @min-[42rem]/shell:grid @min-[42rem]/shell:grid-cols-[minmax(0,1fr)_auto]">
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <CardTitle className="flex min-w-0 items-center gap-2 wrap-anywhere">
          <Server
            aria-hidden
            className="size-4 shrink-0 text-muted-foreground"
          />
          {name}
        </CardTitle>
        {channels.length > 0 && (
          <LinkedChannelsDialog
            groupName={name}
            strategy={strategy}
            channels={channels}
          />
        )}
      </div>
      <div className="ml-auto flex flex-wrap justify-end gap-1 @max-[24rem]/shell:order-last @min-[42rem]/shell:row-span-2">
        {children}
      </div>
      <div className="flex w-full flex-wrap items-center gap-x-3 text-label leading-6 text-muted-foreground tabular-nums @min-[42rem]/shell:gap-x-4 @min-[42rem]/shell:pl-6">
        <span>{tr("agents.agents", { count: nodeCount })}</span>
        <span>{strategy}</span>
        {(group.backlog ?? 0) > 0 && (
          <span>{tr("agents.queued", { count: group.backlog })}</span>
        )}
        <span>
          {group.proxy === "direct"
            ? tr("agents.direct")
            : group.proxy
              ? tr("agents.groupProxy")
              : tr("agents.inheritGlobalProxy")}
        </span>
      </div>
    </CardHeader>
  );
}
