import * as React from "react";
import { agentAPI, type AgentPerformance } from "@/api/agents";
import { ErrorAlert } from "@/components/shared/page-header";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";

const reasons = {
  capacity: "按剩余容量分配",
  latency: "预计投递耗时最短",
  cold: "同级可用节点样本不足，按剩余容量分配",
  close: "耗时接近，按剩余容量分配",
  only: "当前优先级仅一个节点有空位",
  busy: "主用节点已满，等待空位",
  offline: "没有可用节点",
};

function ms(value: number | null) {
  return value == null
    ? "—"
    : value.toLocaleString("zh-CN", { maximumFractionDigits: 1 }) + " ms";
}

export function PerformanceDialog({
  channel,
  close,
}: {
  channel: { id: string; name: string };
  close: () => void;
}) {
  const [data, setData] = React.useState<AgentPerformance>();
  const [error, setError] = React.useState("");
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
      });
    return () => c.abort();
  }, [channel.id, revision]);
  return (
    <Dialog
      open
      onOpenChange={(v) => {
        if (!v) close();
      }}
    >
      <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle className="wrap-anywhere">
            {channel.name} · 节点性能
          </DialogTitle>
          <DialogDescription>
            预计耗时为主从往返时间与平台成功调用耗时的加权平均值之和。每个节点至少需要
            5 个样本，闲置 30 分钟后失效。
          </DialogDescription>
        </DialogHeader>
        <ErrorAlert message={error} />
        {data && (
          <>
            <p className="text-sm leading-relaxed" aria-live="polite">
              {data.strategy === "latency" ? "延迟优先" : "容量优先"} ·{" "}
              {reasons[data.reason]}
            </p>
            <div className="min-w-0 overflow-x-auto">
              <table className="w-full text-right text-sm tabular-nums">
                <thead className="hidden text-xs text-muted-foreground sm:table-header-group">
                  <tr>
                    {[
                      "节点",
                      "平台耗时",
                      "主从 RTT",
                      "预计耗时",
                      "有效样本",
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
                      className="grid grid-cols-2 gap-2 py-3 text-left sm:table-row sm:text-right"
                    >
                      <td className="col-span-2 max-w-48 px-2 text-left wrap-anywhere sm:py-3">
                        {n.name}
                        {n.id === data.selected && (
                          <span className="ml-2 inline-block text-xs font-medium text-primary">
                            当前首选
                          </span>
                        )}
                      </td>
                      {[
                        ["平台耗时", ms(n.provider_ms)],
                        ["主从 RTT", ms(n.rtt_ms)],
                        ["预计耗时", ms(n.estimated_ms)],
                        ["有效样本", n.samples],
                      ].map(([label, value]) => (
                        <td key={label} className="px-2 whitespace-nowrap">
                          <span className="block text-xs text-muted-foreground sm:hidden">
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
        <Button
          className="justify-self-end"
          variant="outline"
          size="sm"
          onClick={() => {
            setError("");
            refresh();
          }}
        >
          刷新数据
        </Button>
      </DialogContent>
    </Dialog>
  );
}
