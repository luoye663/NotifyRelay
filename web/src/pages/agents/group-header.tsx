import * as React from "react";
import { ChevronDown, Server } from "lucide-react";
import type { AgentGroup } from "@/api/agents";
import type { Channel } from "@/api/channels";
import { Button } from "@/components/ui/button";
import { CardHeader, CardTitle } from "@/components/ui/card";
import { tr, useLocale } from "@/i18n";
import { groupLabel } from "@/i18n/metadata";

export function GroupHeader({
  group,
  nodeCount,
  channels,
  onPerformance,
  children,
}: {
  group: AgentGroup;
  nodeCount: number;
  channels: Channel[];
  onPerformance: (channel: Channel) => void;
  children: React.ReactNode;
}) {
  useLocale();
  const [expanded, setExpanded] = React.useState(false);
  const listId = React.useId();
  return (
    <>
      <CardHeader className="flex-row flex-wrap items-center justify-between gap-x-3 px-4 py-3 @min-[42rem]/shell:grid @min-[42rem]/shell:grid-cols-[minmax(0,1fr)_auto]">
        <CardTitle className="flex min-w-0 items-center gap-2 wrap-anywhere">
          <Server
            aria-hidden
            className="size-4 shrink-0 text-muted-foreground"
          />
          {groupLabel(group)}
        </CardTitle>
        <div className="flex flex-wrap gap-1 @min-[42rem]/shell:row-span-2">
          {children}
        </div>
        <div className="flex w-full flex-wrap items-center gap-x-3 text-label leading-6 text-muted-foreground tabular-nums @min-[42rem]/shell:gap-x-4 @min-[42rem]/shell:pl-6">
          <span>{tr("agents.agents", { count: nodeCount })}</span>
          {channels.length > 0 && (
            <button
              type="button"
              className="group inline-flex cursor-pointer items-center gap-1 rounded font-medium text-foreground hover:underline focus-visible:ring-2 focus-visible:ring-ring"
              aria-expanded={expanded}
              aria-controls={listId}
              onClick={() => setExpanded((open) => !open)}
            >
              {tr("agents.linkedChannels", { count: channels.length })}
              <ChevronDown
                aria-hidden
                className="size-3.5 text-muted-foreground group-aria-expanded:rotate-180"
              />
            </button>
          )}
          <span>
            {group.strategy === "latency"
              ? tr("agents.preferLatency")
              : tr("agents.preferCapacity")}
          </span>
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
      {channels.length > 0 && (
        <ul
          id={listId}
          hidden={!expanded}
          className="max-h-[min(16rem,40dvh)] divide-y overflow-y-auto border-t px-4 py-1 text-label"
        >
          {expanded &&
            channels.map((channel) => (
              <li
                key={channel.id}
                className="flex min-h-10 items-center justify-between gap-3 py-1"
              >
                <span className="min-w-0 wrap-anywhere">{channel.name}</span>
                {channel.provider_type !== "notifyrelay" && (
                  <Button
                    size="sm"
                    variant="ghost"
                    className="shrink-0"
                    aria-label={tr("agents.performanceFor", {
                      name: channel.name,
                    })}
                    onClick={() => onPerformance(channel)}
                  >
                    {tr("agents.agentPerformance2")}
                  </Button>
                )}
              </li>
            ))}
        </ul>
      )}
    </>
  );
}
