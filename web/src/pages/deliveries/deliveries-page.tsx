import { useLocale, tr } from "@/i18n";
import { RecordID, ShortID } from "@/components/shared/record-id";
import { useLiveRecords } from "@/hooks/use-live-records";
import { useCurrentView } from "@/hooks/use-current-view";
import { useRecordQuery } from "@/hooks/use-record-query";
import { RecordFilters, RecordPager } from "@/components/shared/record-filters";
import * as React from "react";
import { Link } from "react-router";
import { Activity, ArrowUpRight, RotateCcw, XCircle } from "lucide-react";
import { toast } from "sonner";
import { deliveryAPI, type Delivery } from "@/api/tokens-deliveries-digests";
import { useConfirm } from "@/contexts/confirm";
import { cn } from "@/lib/utils";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import {
  EmptyState,
  ListFeedback,
  ErrorAlert,
} from "@/components/shared/page-header";
import {
  DeliveryDetails,
  DeliveryResult,
  DeliveryStatus,
  DeliveryTime,
} from "./delivery-details";
import { useDeliveryActions } from "./use-delivery-actions";

const ID_LINK_CLASS =
  "group inline-flex max-w-full items-center gap-1 font-mono text-indigo-600 underline-offset-4 transition-colors hover:text-indigo-700 hover:underline focus-visible:rounded-xs focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring dark:text-blue-400 dark:hover:text-blue-300";

export function DeliveriesPage({ mode }: { mode: "all" | "dead" }) {
  useLocale();
  const confirm = useConfirm();
  const isCurrent = useCurrentView();

  const [items, setItems] = React.useState<Delivery[]>([]);
  const [checked, setChecked] = React.useState<string[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");
  const [nextCursor, setNextCursor] = React.useState("");
  const records = useRecordQuery(mode === "dead" ? "dead" : "deliveries");
  const { activeFilters } = records;
  const listControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );

  const load = React.useCallback(
    async (showLoading = false) => {
      listControllerRef.current?.abort();
      const controller = new AbortController();
      listControllerRef.current = controller;
      if (showLoading) setLoading(true);
      try {
        const page = await deliveryAPI.list(
          mode === "dead",
          activeFilters,
          controller.signal,
          !showLoading,
        );
        if (controller.signal.aborted) return;
        setItems(page.items);
        setNextCursor(page.next_cursor ?? "");
        setError("");
        // 实时刷新可能挤走刚勾选的死信，批量操作只对当前页有效。
        setChecked((ids) =>
          ids.filter((id) =>
            page.items.some((item) => item.id === id && item.status === "dead"),
          ),
        );
      } catch (reason) {
        if (controller.signal.aborted) return;
        setError(
          reason instanceof Error
            ? reason.message
            : tr("deliveries.cannotLoadDeliveries"),
        );
      } finally {
        if (listControllerRef.current === controller) {
          listControllerRef.current = undefined;
          setLoading(false);
        }
      }
    },
    [mode, activeFilters],
  );

  const {
    selected,
    detailId,
    detailError,
    detailLoading,
    openDetail,
    closeDetail,
    refresh,
  } = useLiveRecords(tr("deliveries.deliveryHistory"), load, deliveryAPI.get);
  const [replays, setReplays] = React.useState<string[]>([]);
  const visibleItems = React.useRef(items);
  visibleItems.current = items;
  React.useEffect(() => {
    setChecked([]);
    setItems([]);
    setError("");
    setNextCursor("");
    void load(true);
    return () => listControllerRef.current?.abort();
  }, [load]);

  const errorGroups = React.useMemo(
    () =>
      Object.entries(
        items.reduce<Record<string, number>>((acc, item) => {
          const key = item.last_error_code || "UNKNOWN";
          acc[key] = (acc[key] ?? 0) + 1;
          return acc;
        }, {}),
      ),
    [items],
  );

  const { busy, pending, setPending, deliveryActions } = useDeliveryActions(
    async (replayId) => {
      if (replayId) setReplays([replayId]);
      closeDetail();
      await load(false);
    },
    refresh,
  );

  const runBatch = async (action: "replay" | "cancel") => {
    if (busy || !checked.length) return;
    const ok = await confirm({
      title:
        action === "replay"
          ? tr("deliveries.replayDeadLetters")
          : tr("deliveries.cancelDeadLetters"),
      description: tr("deliveries.theSelectedDeadLetters", {
        value1:
          action === "replay" ? tr("deliveries.replay") : tr("common.cancel"),
        value2: checked.length,
      }),
      confirmText:
        action === "replay"
          ? tr("deliveries.replaySelected")
          : tr("deliveries.cancelSelected"),
      destructive: action === "cancel",
    });
    if (!ok || !isCurrent()) return;
    setPending(action);
    try {
      // 等待确认期间列表仍会刷新，不静默缩减或替换用户确认的目标。
      if (
        !checked.every((id) =>
          visibleItems.current.some(
            (item) => item.id === id && item.status === "dead",
          ),
        )
      ) {
        toast.error(tr("deliveries.deadLettersChangedReviewTheSelection"));
        return;
      }
      const result = await deliveryAPI.batch(checked, action);
      if (!isCurrent()) return;
      if (action === "replay") setReplays(result.delivery_ids);
      toast.success(
        action === "replay"
          ? tr("deliveries.replayedDeadLetters", { value1: checked.length })
          : tr("deliveries.cancelledDeadLetters", { value1: checked.length }),
      );
      setChecked([]);
      await load(false);
    } catch (reason) {
      if (!isCurrent()) return;
      toast.error(
        reason instanceof Error
          ? reason.message
          : tr("deliveries.bulkActionFailed"),
      );
    } finally {
      setPending("");
    }
  };

  return (
    <section className="space-y-6">
      <RecordFilters records={records} />

      {!selected && <ErrorAlert message={detailError} />}

      {replays.length > 0 && (
        <div
          role="status"
          className="flex flex-wrap items-center gap-3 rounded-lg border bg-card p-3 text-xs"
        >
          <span>{tr("deliveries.newReplay")}</span>
          {replays.map((id, i) => (
            <Link
              key={id}
              to={`/deliveries?detail=${encodeURIComponent(id)}`}
              className="text-primary underline"
              title={id}
            >
              {tr("deliveries.viewJob")} {i + 1} · {id.slice(-6)}
            </Link>
          ))}
          <Button size="sm" variant="ghost" onClick={() => setReplays([])}>
            {tr("deliveries.collapse")}
          </Button>
        </div>
      )}
      {mode === "dead" && errorGroups.length > 0 && (
        <div className="flex flex-wrap items-center gap-2">
          {errorGroups.map(([code, count]) => (
            <Badge
              key={code}
              variant="danger"
              className="max-w-full font-mono wrap-anywhere whitespace-normal"
            >
              <strong>{count}</strong> {code}
            </Badge>
          ))}
        </div>
      )}

      {mode === "dead" && checked.length > 0 && (
        <div className="flex flex-wrap gap-2 items-center justify-between rounded-lg border border-border bg-card px-4 py-2.5">
          <span className="text-xs text-muted-foreground tabular-nums">
            {tr("deliveries.selected")}{" "}
            {tr("deliveries.deadLetters", { count: checked.length })}
          </span>
          <div className="flex min-w-0 flex-wrap items-center gap-2 @max-[24rem]/shell:w-full @max-[24rem]/shell:[&>button]:flex-1">
            <Button
              variant="outline"
              size="sm"
              disabled={busy}
              loading={pending === "replay"}
              onClick={() => void runBatch("replay")}
            >
              {pending !== "replay" && <RotateCcw className="size-3.5" />}
              {tr("deliveries.replaySelected")}
            </Button>
            <Button
              variant="destructive"
              size="sm"
              disabled={busy}
              loading={pending === "cancel"}
              onClick={() => void runBatch("cancel")}
            >
              {pending !== "cancel" && <XCircle className="size-3.5" />}
              {tr("deliveries.cancelSelected")}
            </Button>
          </div>
        </div>
      )}

      <ListFeedback
        loading={loading}
        error={error}
        empty={items.length === 0}
        onRetry={() => load(true)}
      >
        <EmptyState
          icon={<Activity className="size-4" />}
          title={tr("deliveries.noDeliveries")}
          description={tr("deliveries.noDeliveriesMatchTheseFilters")}
        />
      </ListFeedback>
      {items.length > 0 && (
        <div className="nr-list">
          <table className="w-full text-left text-sm">
            <thead>
              <tr>
                {mode === "dead" && (
                  <th data-cell="select" className="w-10 px-3 py-2.5" />
                )}
                <th data-cell="headline" className="px-4 py-2.5 font-medium">
                  {tr("deliveries.channelAndProvider")}
                </th>
                <th data-cell="state" className="px-4 py-2.5 font-medium">
                  {tr("agents.status")}
                </th>
                <th data-cell="result" className="px-4 py-2.5 font-medium">
                  {tr("deliveries.lastResult")}
                </th>
                <th data-cell="time" className="px-4 py-2.5 font-medium">
                  {tr("deliveries.keyTimes")}
                </th>
                <th data-cell="identity" className="px-4 py-2.5 font-medium">
                  {tr("common.messageId")}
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
              {items.map((item) => {
                return (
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
                    className={cn(
                      "cursor-pointer transition-colors hover:bg-gray-50 focus-visible:bg-indigo-50/60 focus-visible:outline-none dark:even:bg-muted/20 dark:hover:bg-blue-500/[0.045] dark:focus-visible:bg-blue-500/[0.06]",
                      detailId === item.id &&
                        "bg-indigo-50/60 dark:bg-blue-500/[0.08]",
                    )}
                  >
                    {mode === "dead" && (
                      <td
                        data-cell="select"
                        className="px-3 py-3"
                        onClick={(e) => e.stopPropagation()}
                      >
                        <Checkbox
                          disabled={busy}
                          aria-label={tr("deliveries.select", {
                            value1: item.id,
                          })}
                          checked={checked.includes(item.id)}
                          onCheckedChange={(c) =>
                            setChecked((prev) =>
                              c === true
                                ? [...new Set([...prev, item.id])]
                                : prev.filter((id) => id !== item.id),
                            )
                          }
                        />
                      </td>
                    )}
                    <td data-cell="headline" className="px-4 py-3">
                      <p className="font-medium text-foreground">
                        {item.channel_name}
                      </p>
                      <p className="mt-0.5 font-mono text-caption text-muted-foreground tabular-nums">
                        {item.provider_type} · {item.kind} ·{" "}
                        {item.attempt_count}/{item.max_attempts}
                      </p>
                    </td>
                    <td data-cell="state" className="px-4 py-3">
                      <DeliveryStatus item={item} />
                    </td>
                    <td data-cell="result" className="max-w-64 px-4 py-3">
                      <DeliveryResult item={item} />
                    </td>
                    <td
                      data-cell="time"
                      className="px-4 py-3 whitespace-nowrap"
                    >
                      <DeliveryTime item={item} />
                    </td>
                    <td
                      data-cell="identity"
                      data-label={tr("common.messageId")}
                      className="px-4 py-3 font-mono text-xs"
                    >
                      <Link
                        to={`/messages?detail=${encodeURIComponent(item.message_id)}`}
                        onClick={(e) => e.stopPropagation()}
                        onKeyDown={(e) => e.stopPropagation()}
                        title={tr("deliveries.viewMessage", {
                          value1: item.message_id,
                        })}
                        className={ID_LINK_CLASS}
                      >
                        <ShortID value={item.message_id} />
                        <ArrowUpRight className="size-3 shrink-0 opacity-70 transition-opacity group-hover:opacity-100" />
                      </Link>
                    </td>
                    <td
                      data-cell="actions"
                      className="px-4 py-3 text-right"
                      onClick={(e) => e.stopPropagation()}
                    >
                      {deliveryActions(item)}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      <RecordPager records={records} next={nextCursor} loading={loading} />

      <Dialog
        open={Boolean(selected) || (Boolean(detailId) && detailLoading)}
        onOpenChange={(open) => {
          if (!open) {
            closeDetail();
          }
        }}
      >
        <DialogContent className="max-w-2xl">
          {selected ? (
            <>
              <DialogHeader>
                <p className="text-caption font-medium text-muted-foreground">
                  {tr("channels.deliveryDetails")}
                </p>
                <DialogTitle>{selected.channel_name}</DialogTitle>
                <RecordID value={selected.id} />
              </DialogHeader>

              <div className="@container mt-3 space-y-4">
                <ErrorAlert message={detailError} />
                <DeliveryDetails
                  item={selected}
                  loading={detailLoading}
                  actions={
                    !detailLoading && !detailError && deliveryActions(selected)
                  }
                />
              </div>
            </>
          ) : (
            <div className="space-y-4 py-2">
              <DialogHeader>
                <p className="text-caption font-medium text-muted-foreground">
                  {tr("channels.deliveryDetails")}
                </p>
                <DialogTitle>
                  {tr("deliveries.loadingDeliveryDetails")}
                </DialogTitle>
                {detailId && (
                  <code className="text-xs text-muted-foreground">
                    {detailId}
                  </code>
                )}
              </DialogHeader>
              <Skeleton className="h-24 w-full" />
              <Skeleton className="h-16 w-full" />
            </div>
          )}
        </DialogContent>
      </Dialog>
    </section>
  );
}
