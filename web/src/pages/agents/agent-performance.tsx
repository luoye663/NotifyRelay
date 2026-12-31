import { useLocale, tr, language } from "@/i18n";
import * as React from "react";
import { Server } from "lucide-react";
import type { AgentPerformance } from "@/api/agents";
import type { Channel } from "@/api/channels";
import { ErrorAlert } from "@/components/shared/page-header";
import { Button } from "@/components/ui/button";

const reasons = {
  get capacity() {
    return tr("agents.basedOnAvailableCapacity");
  },
  get latency() {
    return tr("agents.lowestEstimatedLatency");
  },
  get cold() {
    return tr("agents.insufficientSamplesAtThisPriorityUsing");
  },
  get close() {
    return tr("agents.similarLatencyUsingAvailableCapacity");
  },
  get only() {
    return tr("agents.onlyOneAgentAtThisPriority");
  },
  get busy() {
    return tr("agents.primaryAgentsAtCapacityWaitingFor");
  },
  get offline() {
    return tr("agents.noAgentsAvailable");
  },
};

function ms(value: number | null) {
  return value == null
    ? "—"
    : value.toLocaleString(language(), { maximumFractionDigits: 1 }) + " ms";
}

export interface PerformanceResult {
  data?: AgentPerformance;
  error?: string;
  loading: boolean;
}

interface ChannelMetrics {
  channel: Channel;
  node: AgentPerformance["nodes"][number];
  preferredReason?: AgentPerformance["reason"];
}

export interface NodeGroup {
  id: string;
  name: string;
  rows: ChannelMetrics[];
}

const metrics = [
  "agents.providerLatency",
  "agents.serverRtt",
  "agents.estimatedTime",
  "agents.validSamples",
];

export function PerformanceTable({ groups }: { groups: NodeGroup[] }) {
  useLocale();
  return (
    <table
      aria-label={tr("agents.channelPerformance")}
      className="block w-full table-fixed text-right text-sm tabular-nums @min-[32rem]:table"
    >
      <thead className="sticky top-0 z-10 hidden bg-card text-caption text-muted-foreground shadow-[inset_0_-1px_0_var(--border)] @min-[32rem]:table-header-group">
        <tr>
          {["agents.channel", ...metrics].map((key) => (
            <th
              key={key}
              scope="col"
              className="py-2.5 pl-2 font-normal first:w-[39%] first:pl-0 first:text-left"
            >
              {tr(key)}
            </th>
          ))}
        </tr>
      </thead>
      {groups.map((group) => (
        <tbody
          key={group.id}
          aria-label={group.name}
          className="block border-b last:border-b-0 @min-[32rem]:table-row-group"
        >
          <tr className="block @min-[32rem]:table-row">
            <th
              scope="rowgroup"
              colSpan={metrics.length + 1}
              className="block pt-4 pb-1 text-left @min-[32rem]:table-cell"
            >
              <h3 className="flex items-start gap-2 font-semibold wrap-anywhere">
                <Server
                  aria-hidden
                  className="mt-0.5 size-4 shrink-0 text-muted-foreground"
                />
                {group.name}
              </h3>
            </th>
          </tr>
          {group.rows.map((row) => (
            <ChannelRow key={row.channel.id} {...row} />
          ))}
        </tbody>
      ))}
    </table>
  );
}

const ChannelRow = React.memo(function ChannelRow({
  channel,
  node,
  preferredReason,
}: ChannelMetrics) {
  useLocale();
  return (
    <tr className="grid grid-cols-2 gap-x-3 gap-y-2 border-b border-border/60 py-3 text-left align-top last:border-b-0 last:pb-4 @min-[32rem]:table-row @min-[32rem]:text-right">
      <th
        scope="row"
        className="col-span-2 text-left font-normal wrap-anywhere @min-[32rem]:py-2"
      >
        <span>{channel.name}</span>
        {preferredReason && (
          <>
            <span className="ml-2 inline-block text-caption font-medium text-primary dark:text-blue-400">
              {tr("agents.preferredNow")}
            </span>
            <span className="mt-0.5 block text-caption text-muted-foreground">
              {reasons[preferredReason]}
            </span>
          </>
        )}
      </th>
      {[
        ms(node.provider_ms),
        ms(node.rtt_ms),
        ms(node.estimated_ms),
        node.samples,
      ].map((value, i) => (
        <td
          key={metrics[i]}
          className="wrap-anywhere @min-[32rem]:py-2 @min-[32rem]:pl-2"
        >
          <span className="block text-caption text-muted-foreground @min-[32rem]:hidden">
            {tr(metrics[i])}
          </span>
          {value}
        </td>
      ))}
    </tr>
  );
});

export function ChannelStatus({
  channel,
  result,
  onRetry,
}: {
  channel: Channel;
  result?: PerformanceResult;
  onRetry: (id: string) => void;
}) {
  useLocale();
  const { data, error } = result ?? {};
  if (error) {
    return (
      <ErrorAlert
        message={tr("agents.performanceError", { name: channel.name, error })}
        className="items-center px-3 py-2"
        action={
          <Button
            type="button"
            variant="outline"
            size="sm"
            className="shrink-0"
            aria-label={tr("agents.retryPerformance", { name: channel.name })}
            onClick={() => onRetry(channel.id)}
          >
            {tr("common.retry")}
          </Button>
        }
      />
    );
  }
  return (
    <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 py-1 text-sm">
      <span>{channel.name}</span>
      <span className="text-caption text-muted-foreground">
        {!data ? (
          <span role="status">{tr("common.loading")}</span>
        ) : data.nodes.length ? (
          reasons[data.reason]
        ) : (
          tr("agents.noAgentsAvailable")
        )}
      </span>
    </div>
  );
}
