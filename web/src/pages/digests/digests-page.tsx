import { useRecordDetail } from "@/hooks/use-live-records";
import { RecordID } from "@/components/shared/record-id";
import * as React from "react";
import { Link, useSearchParams } from "react-router";
import { Boxes } from "lucide-react";
import { toast } from "sonner";
import { digestAPI, type DigestBucket } from "@/api/tokens-deliveries-digests";
import { useConfirm } from "@/contexts/confirm";
import { formatDate } from "@/lib/format";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { NativeSelect } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import {
  EmptyState,
  ErrorAlert,
  PageHeader,
} from "@/components/shared/page-header";
import { HealthDot, StatusBadge } from "@/components/shared/status-badge";

const VALID_STATUSES = ["", "open", "processing", "error", "flushed"];

export function DigestsPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const confirm = useConfirm();

  const rawStatus = searchParams.get("digest_status") ?? "";
  const status = VALID_STATUSES.includes(rawStatus) ? rawStatus : "";

  const [items, setItems] = React.useState<DigestBucket[]>([]);
  const {
    selected,
    detailLoading,
    detailError,
    detailId,
    openDetail,
    closeDetail,
    fetchDetail,
  } = useRecordDetail("摘要桶", digestAPI.get);
  const [busy, setBusy] = React.useState(false);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");

  const listControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );
  const load = React.useCallback(
    async (silent = false) => {
      listControllerRef.current?.abort();
      const controller = new AbortController();
      listControllerRef.current = controller;
      try {
        const result = await digestAPI.list(status, controller.signal, silent);
        if (controller.signal.aborted) return;
        setItems(result.items);
        setError("");
      } catch (reason) {
        if (controller.signal.aborted) return;
        setError(reason instanceof Error ? reason.message : "无法加载摘要桶");
      } finally {
        if (listControllerRef.current === controller) {
          listControllerRef.current = undefined;
          setLoading(false);
        }
      }
    },
    [status],
  );

  React.useEffect(() => {
    setLoading(true);
    void load();
    return () => listControllerRef.current?.abort();
  }, [load]);

  // 摘要窗口会在没有投递事件时变化，列表和打开的样本需要一起更新。
  React.useEffect(() => {
    let active = true;
    let timer = 0;
    const schedule = () => {
      window.clearTimeout(timer);
      if (active && !document.hidden) timer = window.setTimeout(tick, 3000);
    };
    const tick = () => {
      window.clearTimeout(timer);
      if (!document.hidden)
        void Promise.all([load(true), fetchDetail(true)]).then(schedule);
    };
    schedule();
    document.addEventListener("visibilitychange", tick);
    return () => {
      active = false;
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", tick);
    };
  }, [load, fetchDetail]);

  const setStatusFilter = (next: string) => {
    const nextParams = new URLSearchParams(searchParams);
    nextParams.delete("detail");
    if (next) nextParams.set("digest_status", next);
    else nextParams.delete("digest_status");
    setSearchParams(nextParams, { replace: true });
  };

  const runAction = async (item: DigestBucket, action: "close" | "retry") => {
    if (action === "close") {
      const ok = await confirm({
        title: "关闭摘要桶",
        description: "确认立即关闭此摘要桶并触发汇总输出？",
        confirmText: "立即关闭",
        destructive: true,
      });
      if (!ok) return;
    }
    setBusy(true);
    try {
      await digestAPI.action(item.id, action);
      toast.success(action === "close" ? "摘要桶已关闭" : "已触发重试");
      closeDetail();
      await load();
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "摘要操作失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="space-y-6">
      <PageHeader
        title="摘要桶"
        description="查看聚合窗口、压缩计数以及被省略的样本消息。"
      />

      <div className="flex flex-wrap items-end gap-3 rounded-lg border border-border bg-card p-3.5">
        <div className="w-48 space-y-1">
          <Label htmlFor="digest-status">状态</Label>
          <NativeSelect
            id="digest-status"
            value={status}
            onChange={(e) => setStatusFilter(e.target.value)}
          >
            <option value="">全部状态</option>
            <option value="open">开放</option>
            <option value="processing">处理中</option>
            <option value="error">异常</option>
            <option value="flushed">已输出</option>
          </NativeSelect>
        </div>
        {status && (
          <Button variant="outline" onClick={() => setStatusFilter("")}>
            清除筛选
          </Button>
        )}
        <span className="ml-auto text-xs text-muted-foreground tabular-nums">
          {items.length} 个摘要桶 · 每 3 秒刷新
        </span>
      </div>

      <ErrorAlert message={error || detailError} />

      {loading && items.length === 0 ? (
        <div className="space-y-2">
          {Array.from({ length: 4 }).map((_, i) => (
            <Skeleton key={i} className="h-16 w-full rounded-lg" />
          ))}
        </div>
      ) : items.length === 0 ? (
        <EmptyState
          icon={<Boxes className="size-4" />}
          title="暂无摘要桶"
          description="当路由目标配置为摘要投递模式后，聚合桶会显示在这里。"
        />
      ) : (
        <div className="nr-list nr-digests">
          <table className="w-full text-left text-sm">
            <thead className="border-b border-border bg-muted/65 text-[11px] font-semibold tracking-wider text-muted-foreground uppercase">
              <tr>
                <th data-cell="headline" className="px-4 py-2.5 font-medium">
                  聚合键与窗口
                </th>
                <th data-cell="state" className="px-4 py-2.5 font-medium">
                  状态
                </th>
                <th data-cell="counts" className="px-4 py-2.5 font-medium">
                  总数 / 样本 / 省略
                </th>
                <th
                  data-cell="actions"
                  className="px-4 py-2.5 text-right font-medium"
                >
                  操作
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {items.map((item) => (
                <tr
                  key={item.id}
                  tabIndex={0}
                  onClick={() => openDetail(item)}
                  onKeyDown={(e) => {
                    if (
                      e.currentTarget === e.target &&
                      (e.key === "Enter" || e.key === " ")
                    ) {
                      e.preventDefault();
                      openDetail(item);
                    }
                  }}
                  className="cursor-pointer transition-colors hover:bg-gray-50 focus-visible:bg-indigo-50/60 focus-visible:outline-none dark:even:bg-muted/20 dark:hover:bg-blue-500/[0.045] dark:focus-visible:bg-blue-500/[0.06]"
                >
                  <td data-cell="headline" className="px-4 py-3">
                    <div className="flex items-center gap-2.5">
                      <HealthDot status={item.status} />
                      <div className="min-w-0">
                        <p
                          title={item.aggregation_key}
                          className="truncate font-mono text-xs font-semibold text-foreground"
                        >
                          {item.aggregation_key}
                        </p>
                        <p className="mt-0.5 font-mono text-[11px] text-muted-foreground tabular-nums">
                          {item.channel_name} · {formatDate(item.window_start)}{" "}
                          – {formatDate(item.window_end)}
                        </p>
                      </div>
                    </div>
                  </td>
                  <td data-cell="state" className="px-4 py-3">
                    <StatusBadge status={item.status} />
                  </td>
                  <td
                    data-cell="counts"
                    className="px-4 py-3 font-mono text-xs text-foreground tabular-nums"
                  >
                    {item.item_count} / {item.stored_count} /{" "}
                    {item.dropped_count}
                  </td>
                  <td
                    data-cell="actions"
                    className="px-4 py-3 text-right"
                    onClick={(e) => e.stopPropagation()}
                  >
                    <div className="inline-flex items-center gap-1.5">
                      {item.status === "open" && (
                        <Button
                          variant="destructive-outline"
                          size="sm"
                          disabled={busy}
                          onClick={() => void runAction(item, "close")}
                        >
                          立即关闭
                        </Button>
                      )}
                      {item.status === "error" && (
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={busy}
                          onClick={() => void runAction(item, "retry")}
                        >
                          重试
                        </Button>
                      )}
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <Dialog
        open={Boolean(selected) || (!!detailId && detailLoading)}
        onOpenChange={(open) => {
          if (!open) closeDetail();
        }}
      >
        <DialogContent className="max-w-2xl">
          {!selected && <DialogTitle>正在加载摘要详情…</DialogTitle>}
          {selected && (
            <>
              <DialogHeader>
                <p className="text-[11px] font-medium text-muted-foreground">
                  摘要详情
                </p>
                <DialogTitle className="font-mono">
                  {selected.aggregation_key}
                </DialogTitle>
                <RecordID value={selected.id} />
              </DialogHeader>

              <div className="mt-3 space-y-4">
                <ErrorAlert message={detailError || selected.last_error} />

                <dl className="grid grid-cols-3 divide-x divide-border rounded-lg border border-border bg-muted/30">
                  <div className="px-3 py-2.5 text-center">
                    <dt className="text-[11px] text-muted-foreground">总数</dt>
                    <dd className="mt-1 font-mono text-lg font-semibold tabular-nums">
                      {selected.item_count}
                    </dd>
                  </div>
                  <div className="px-3 py-2.5 text-center">
                    <dt className="text-[11px] text-muted-foreground">样本</dt>
                    <dd className="mt-1 font-mono text-lg font-semibold tabular-nums">
                      {selected.stored_count}
                    </dd>
                  </div>
                  <div className="px-3 py-2.5 text-center">
                    <dt className="text-[11px] text-muted-foreground">省略</dt>
                    <dd className="mt-1 font-mono text-lg font-semibold tabular-nums">
                      {selected.dropped_count}
                    </dd>
                  </div>
                </dl>

                {selected.output_delivery_id && (
                  <p className="text-xs text-muted-foreground">
                    输出投递：
                    <Link
                      className="text-primary underline"
                      to={`/deliveries?detail=${encodeURIComponent(selected.output_delivery_id)}`}
                    >
                      {selected.output_delivery_id}
                    </Link>
                  </p>
                )}

                <div className="space-y-2">
                  <h3 className="text-xs font-semibold text-foreground">
                    样本消息
                  </h3>
                  {detailLoading && !selected.items?.length ? (
                    <Skeleton className="h-20 w-full" />
                  ) : selected.items?.length ? (
                    <ol className="divide-y divide-border rounded-lg border border-border">
                      {selected.items.map((sample) => (
                        <li key={sample.id} className="space-y-1 px-3.5 py-2.5">
                          <Link
                            className="text-xs font-medium text-primary hover:underline"
                            to={`/messages?detail=${encodeURIComponent(sample.id)}`}
                          >
                            {sample.title || "(无标题)"}
                          </Link>
                          <p className="text-xs whitespace-pre-wrap text-muted-foreground">
                            {sample.content}
                          </p>
                        </li>
                      ))}
                    </ol>
                  ) : (
                    <p className="text-xs text-muted-foreground">暂无样本</p>
                  )}
                </div>
              </div>
            </>
          )}
        </DialogContent>
      </Dialog>
    </section>
  );
}
