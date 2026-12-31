import { useLocale, tr } from "@/i18n";
import { useRecordDetail } from "@/hooks/use-live-records";
import { useCurrentView } from "@/hooks/use-current-view";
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
  ListFeedback,
  ErrorAlert,
  PageHeader,
} from "@/components/shared/page-header";
import { HealthDot, StatusBadge } from "@/components/shared/status-badge";

const VALID_STATUSES = ["", "open", "processing", "error", "flushed"];

export function DigestsPage() {
  useLocale();
  const [searchParams, setSearchParams] = useSearchParams();
  const confirm = useConfirm();
  const isCurrent = useCurrentView();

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
  } = useRecordDetail(tr("common.digestBuckets"), digestAPI.get);
  const [pendingId, setPendingId] = React.useState("");
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");
  const actionable = React.useRef<DigestBucket[]>([]);
  actionable.current = error ? [] : items;

  const listControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );
  const load = React.useCallback(
    async (silent = false) => {
      if (silent && listControllerRef.current) return;
      if (!silent) setLoading(true);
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
        setError(
          reason instanceof Error
            ? reason.message
            : tr("digests.cannotLoadDigestBuckets"),
        );
      } finally {
        if (listControllerRef.current === controller) {
          listControllerRef.current = undefined;
          setLoading(false);
        }
      }
    },
    [status],
  );

  React.useLayoutEffect(() => {
    setItems([]);
    setError("");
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
    if (pendingId || error) return;
    if (action === "close") {
      const ok = await confirm({
        title: tr("digests.closeDigestBucket"),
        description: tr("digests.closeTheBucketAndSendIts"),
        confirmText: tr("digests.closeNow"),
        destructive: true,
      });
      if (!ok) return;
    }
    // 确认期间轮询可能已关闭摘要桶，或最新一次读取失败。
    if (
      !isCurrent() ||
      !actionable.current.some(
        (row) => row.id === item.id && row.status === item.status,
      )
    )
      return;
    setPendingId(item.id);
    try {
      await digestAPI.action(item.id, action);
      if (!isCurrent()) return;
      toast.success(
        action === "close"
          ? tr("digests.digestBucketClosed")
          : tr("digests.retryRequested"),
      );
      await load();
    } catch (reason) {
      if (!isCurrent()) return;
      toast.error(
        reason instanceof Error
          ? reason.message
          : tr("digests.digestActionFailed"),
      );
    } finally {
      setPendingId("");
    }
  };

  return (
    <section className="space-y-6">
      <PageHeader
        title={tr("common.digestBuckets")}
        description={tr("digests.viewAggregationWindowsCompressionCountsAnd")}
      />

      <div className="flex flex-wrap items-end gap-3 rounded-lg border border-border bg-card p-3.5">
        <div className="w-48 space-y-1">
          <Label htmlFor="digest-status">{tr("agents.status")}</Label>
          <NativeSelect
            id="digest-status"
            value={status}
            onChange={(e) => setStatusFilter(e.target.value)}
          >
            <option value="">{tr("channels.allStatuses")}</option>
            <option value="open">{tr("common.open")}</option>
            <option value="processing">{tr("common.processing")}</option>
            <option value="error">{tr("common.error")}</option>
            <option value="flushed">{tr("common.flushed")}</option>
          </NativeSelect>
        </div>
        {status && (
          <Button variant="outline" onClick={() => setStatusFilter("")}>
            {tr("channels.clearFilters")}
          </Button>
        )}
        <span className="ml-auto text-xs text-muted-foreground tabular-nums">
          {tr("digests.bucketsRefreshesEveryS", { count: items.length })}
        </span>
      </div>

      {!selected && <ErrorAlert message={detailError} />}

      <ListFeedback
        loading={loading}
        error={error}
        empty={items.length === 0}
        onRetry={load}
      >
        <EmptyState
          icon={<Boxes className="size-4" />}
          title={tr("digests.noDigestBuckets")}
          description={tr("digests.bucketsAppearWhenARouteTarget")}
        />
      </ListFeedback>
      {items.length > 0 && (
        <div className="nr-list nr-digests">
          <table className="w-full text-left text-sm">
            <thead>
              <tr>
                <th data-cell="headline" className="px-4 py-2.5 font-medium">
                  {tr("digests.keyAndWindow")}
                </th>
                <th data-cell="state" className="px-4 py-2.5 font-medium">
                  {tr("agents.status")}
                </th>
                <th data-cell="counts" className="px-4 py-2.5 font-medium">
                  {tr("digests.totalSamplesOmitted")}
                </th>
                <th
                  data-cell="actions"
                  className="px-4 py-2.5 text-right font-medium"
                >
                  {tr("common.action")}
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
                        <p className="mt-0.5 text-caption text-muted-foreground tabular-nums">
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
                    data-label={tr("digests.totalSamplesOmitted")}
                    className="px-4 py-3 text-xs text-foreground tabular-nums"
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
                          disabled={!!pendingId || !!error}
                          loading={pendingId === item.id}
                          onClick={() => void runAction(item, "close")}
                        >
                          {tr("digests.closeNow")}
                        </Button>
                      )}
                      {item.status === "error" && (
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={!!pendingId || !!error}
                          loading={pendingId === item.id}
                          onClick={() => void runAction(item, "retry")}
                        >
                          {tr("common.retry")}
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
          {!selected && (
            <DialogTitle>{tr("digests.loadingDigestDetails")}</DialogTitle>
          )}
          {selected && (
            <>
              <DialogHeader>
                <p className="text-caption font-medium text-muted-foreground">
                  {tr("digests.digestDetails")}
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
                    <dt className="text-caption text-muted-foreground">
                      {tr("digests.total")}
                    </dt>
                    <dd className="mt-1 text-lg font-semibold tabular-nums">
                      {selected.item_count}
                    </dd>
                  </div>
                  <div className="px-3 py-2.5 text-center">
                    <dt className="text-caption text-muted-foreground">
                      {tr("digests.samples")}
                    </dt>
                    <dd className="mt-1 text-lg font-semibold tabular-nums">
                      {selected.stored_count}
                    </dd>
                  </div>
                  <div className="px-3 py-2.5 text-center">
                    <dt className="text-caption text-muted-foreground">
                      {tr("digests.omitted")}
                    </dt>
                    <dd className="mt-1 text-lg font-semibold tabular-nums">
                      {selected.dropped_count}
                    </dd>
                  </div>
                </dl>

                {selected.output_delivery_id && (
                  <p className="text-xs text-muted-foreground">
                    {tr("digests.outputDelivery")}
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
                    {tr("digests.sampleMessages")}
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
                            {sample.title || tr("digests.untitled")}
                          </Link>
                          <p className="text-xs whitespace-pre-wrap text-muted-foreground">
                            {sample.content}
                          </p>
                        </li>
                      ))}
                    </ol>
                  ) : (
                    <p className="text-xs text-muted-foreground">
                      {tr("digests.noSamples")}
                    </p>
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
