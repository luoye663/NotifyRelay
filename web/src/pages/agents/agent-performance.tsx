import { useLocale, tr, language } from "@/i18n";
import * as React from "react";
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

export const PerformanceDetails = React.memo(function PerformanceDetails({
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
  let status: React.ReactNode;
  if (channel.provider_type === "notifyrelay") {
    status = tr("agents.nativePush");
  } else if (data) {
    status = data.nodes.length
      ? reasons[data.reason]
      : tr("agents.noAgentsAvailable");
  } else if (!error) {
    status = <span role="status">{tr("common.loading")}</span>;
  }

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <h3 className="min-w-0 text-sm font-medium wrap-anywhere">
          {channel.name}
        </h3>
        {status && (
          <span className="text-caption text-muted-foreground">{status}</span>
        )}
      </div>
      <ErrorAlert
        message={error}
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
      {data && data.nodes.length > 0 && (
        <PerformanceTable name={channel.name} data={data} />
      )}
    </div>
  );
});

function PerformanceTable({
  name,
  data,
}: {
  name: string;
  data: AgentPerformance;
}) {
  const metrics = [
    tr("agents.providerLatency"),
    tr("agents.serverRtt"),
    tr("agents.estimatedTime"),
    tr("agents.validSamples"),
  ];
  return (
    <table
      aria-label={tr("agents.performanceFor", { name })}
      className="block w-full table-fixed text-right text-sm tabular-nums @min-[32rem]:table"
    >
      <thead className="hidden text-caption text-muted-foreground @min-[32rem]:table-header-group">
        <tr>
          {[tr("agents.agent"), ...metrics].map((title) => (
            <th
              key={title}
              scope="col"
              className="py-1 pl-2 font-normal first:w-[30%] first:pl-0 first:text-left"
            >
              {title}
            </th>
          ))}
        </tr>
      </thead>
      <tbody className="block divide-y divide-border/60 @min-[32rem]:table-row-group">
        {data.nodes.map((n) => (
          <tr
            key={n.id}
            className="grid grid-cols-2 gap-x-3 gap-y-2 py-3 text-left first:pt-1 last:pb-0 @min-[32rem]:table-row @min-[32rem]:text-right"
          >
            <th
              scope="row"
              className="col-span-2 text-left font-normal wrap-anywhere @min-[32rem]:py-2"
            >
              {n.name}
              {n.id === data.selected && (
                <span className="ml-2 inline-block text-caption font-medium text-primary dark:text-blue-400">
                  {tr("agents.preferredNow")}
                </span>
              )}
            </th>
            {[
              ms(n.provider_ms),
              ms(n.rtt_ms),
              ms(n.estimated_ms),
              n.samples,
            ].map((value, i) => (
              <td key={metrics[i]} className="wrap-anywhere @min-[32rem]:pl-2">
                <span className="block text-caption text-muted-foreground @min-[32rem]:hidden">
                  {metrics[i]}
                </span>
                {value}
              </td>
            ))}
          </tr>
        ))}
      </tbody>
    </table>
  );
}
