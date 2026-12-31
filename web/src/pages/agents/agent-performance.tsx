import { useLocale, tr, language } from "@/i18n";
import * as React from "react";
import { ArrowLeft } from "lucide-react";
import { agentAPI, type AgentPerformance } from "@/api/agents";
import { ErrorAlert } from "@/components/shared/page-header";
import { Button } from "@/components/ui/button";
import {
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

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

export function PerformanceDetails({
  channel,
  onBack,
}: {
  channel: { id: string; name: string };
  onBack: () => void;
}) {
  useLocale();
  const [data, setData] = React.useState<AgentPerformance>();
  const [error, setError] = React.useState("");
  const [loading, setLoading] = React.useState(true);
  const [revision, refresh] = React.useReducer((v) => v + 1, 0);
  React.useEffect(() => {
    const c = new AbortController();
    agentAPI
      .performance(channel.id, c.signal)
      .then((v) => {
        if (!c.signal.aborted) setData(v);
      })
      .catch((err) => {
        if (!c.signal.aborted) setError(err.message);
      })
      .finally(() => {
        if (!c.signal.aborted) setLoading(false);
      });
    return () => c.abort();
  }, [channel.id, revision]);
  return (
    <>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        className="-mt-1 -ml-2 mb-3 shrink-0 self-start px-2"
        autoFocus
        onClick={onBack}
      >
        <ArrowLeft aria-hidden />
        {tr("agents.backToLinkedChannels")}
      </Button>
      <div className="@container min-h-0 space-y-4 overflow-y-auto overscroll-contain">
        <DialogHeader>
          <DialogTitle className="wrap-anywhere">
            {channel.name} {tr("agents.agentPerformance")}
          </DialogTitle>
          <DialogDescription>
            {tr("agents.estimatedLatencyCombinesTheWeightedAverages")}
          </DialogDescription>
        </DialogHeader>
        <ErrorAlert message={error} />
        {loading && (
          <p role="status" className="text-label text-muted-foreground">
            {tr("common.loading")}
          </p>
        )}
        {data && (
          <>
            <p className="text-sm leading-relaxed" aria-live="polite">
              {data.strategy === "latency"
                ? tr("agents.preferLatency")
                : tr("agents.preferCapacity")}{" "}
              · {reasons[data.reason]}
            </p>
            <div className="min-w-0 overflow-x-auto">
              <table className="w-full text-right text-sm tabular-nums">
                <thead className="hidden text-xs text-muted-foreground @min-[32rem]:table-header-group">
                  <tr>
                    {[
                      tr("agents.agent"),
                      tr("agents.providerLatency"),
                      tr("agents.serverRtt"),
                      tr("agents.estimatedTime"),
                      tr("agents.validSamples"),
                    ].map((title) => (
                      <th
                        key={title}
                        className="px-2 py-2 font-medium first:text-left"
                      >
                        {title}
                      </th>
                    ))}
                  </tr>
                </thead>
                <tbody className="divide-y">
                  {data.nodes.map((n) => (
                    <tr
                      key={n.id}
                      className="grid grid-cols-2 gap-2 py-3 text-left @min-[32rem]:table-row @min-[32rem]:text-right"
                    >
                      <td className="col-span-2 max-w-48 px-2 text-left wrap-anywhere @min-[32rem]:py-3">
                        {n.name}
                        {n.id === data.selected && (
                          <span className="ml-2 inline-block text-xs font-medium text-primary">
                            {tr("agents.preferredNow")}
                          </span>
                        )}
                      </td>
                      {[
                        [tr("agents.providerLatency"), ms(n.provider_ms)],
                        [tr("agents.serverRtt"), ms(n.rtt_ms)],
                        [tr("agents.estimatedTime"), ms(n.estimated_ms)],
                        [tr("agents.validSamples"), n.samples],
                      ].map(([label, value]) => (
                        <td key={label} className="px-2 whitespace-nowrap">
                          <span className="block text-xs text-muted-foreground @min-[32rem]:hidden">
                            {label}
                          </span>
                          {value}
                        </td>
                      ))}
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </>
        )}
      </div>
      <Button
        className="mt-4 shrink-0 self-end"
        variant="outline"
        size="sm"
        disabled={loading}
        onClick={() => {
          setError("");
          setLoading(true);
          refresh();
        }}
      >
        {tr("agents.refreshData")}
      </Button>
    </>
  );
}
