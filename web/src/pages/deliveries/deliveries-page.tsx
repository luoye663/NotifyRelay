import { RecordID, ShortID } from "@/components/shared/record-id";
import { useLiveRecords } from "@/hooks/use-live-records";
import { useRecordQuery } from "@/hooks/use-record-query";
import { RecordFilters, RecordPager } from "@/components/shared/record-filters";
import * as React from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { Activity, ArrowUpRight, RotateCcw, XCircle } from "lucide-react";
import { toast } from "sonner";
import { deliveryAPI, type Delivery } from "@/api/tokens-deliveries-digests";
import { useConfirm } from "@/contexts/confirm";
import { formatDate } from "@/lib/format";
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
  ErrorAlert,
  PageHeader,
} from "@/components/shared/page-header";
import { StatusBadge } from "@/components/shared/status-badge";

const DEVICE_STATES = {
  read: "已读",
  received: "已接收",
  cancelled: "已取消",
  expired: "已过期",
  enqueued: "已入箱",
} as const;
const ID_LINK_CLASS =
  "group inline-flex max-w-full items-center gap-1 font-mono text-indigo-600 underline-offset-4 transition-colors hover:text-indigo-700 hover:underline focus-visible:rounded-xs focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring dark:text-blue-400 dark:hover:text-blue-300";

function hasDeliveryError(item: Delivery) {
  if (item.status === "succeeded") return false;
  return Boolean(item.last_error_code || item.last_error_message);
}

const resultLabels: Record<string, string> = {
  succeeded: "发送成功",
  pending: "等待发送",
  processing: "正在发送",
  retry: "等待重试",
  cancelled: "已取消",
  skipped: "已跳过",
  dead: "投递失败",
};

function DeliveryResult({ item }: { item: Delivery }) {
  // 成功记录可能带有历史提供方代码 OK。只对失败摘要限行，保留完整的排障代码。
  const error = hasDeliveryError(item);
  const code = error && item.last_error_code;
  const message = error && item.last_error_message;
  return (
    <div className="text-caption wrap-anywhere">
      <div className="flex flex-wrap gap-x-2 font-medium">
        {item.last_http_status ? (
          <code>HTTP {item.last_http_status}</code>
        ) : null}
        {code && <code>{code}</code>}
        {!item.last_http_status && !code && (resultLabels[item.status] ?? "-")}
      </div>
      {message && (
        <p title={message} className="line-clamp-2 text-muted-foreground">
          {message}
        </p>
      )}
    </div>
  );
}

function keyTime(item: Delivery) {
  if (item.completed_at) return { label: "完成", value: item.completed_at };
  if (item.status === "retry")
    return { label: "下次重试", value: item.available_at };
  if (item.status === "pending")
    return { label: "计划发送", value: item.available_at };
  if (item.first_attempt_at)
    return { label: "首次尝试", value: item.first_attempt_at };
  return { label: "创建", value: item.created_at || item.available_at };
}

export function DeliveriesPage({
  initialMode = "all",
}: {
  initialMode?: "all" | "dead";
}) {
  const location = useLocation();
  const navigate = useNavigate();

  const confirm = useConfirm();

  const mode: "all" | "dead" =
    location.pathname === "/dead-letters" ? "dead" : initialMode;

  const [items, setItems] = React.useState<Delivery[]>([]);
  const [checked, setChecked] = React.useState<string[]>([]);
  const [busy, setBusy] = React.useState(false);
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
        setError(reason instanceof Error ? reason.message : "无法加载投递任务");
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
  } = useLiveRecords("投递记录", load, deliveryAPI.get);
  const [replays, setReplays] = React.useState<string[]>([]);
  const visibleItems = React.useRef(items);
  visibleItems.current = items;
  React.useEffect(() => {
    setChecked([]);
    setItems([]);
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

  const runAction = async (
    item: Delivery,
    action: "retry-now" | "replay" | "cancel",
  ) => {
    if (action === "cancel" || action === "replay") {
      const ok = await confirm({
        title: action === "cancel" ? "取消投递" : "重放投递",
        description:
          action === "cancel"
            ? "确认取消此投递？处理中任务的旧 Worker 结果将被忽略。"
            : "确认创建一个新的重放投递？",
        confirmText: action === "cancel" ? "取消投递" : "创建重放",
        destructive: action === "cancel",
      });
      if (!ok) return;
    }
    setBusy(true);
    try {
      const result = await deliveryAPI.action(item.id, action);
      if (result.delivery_id) setReplays([result.delivery_id]);
      toast.success(
        action === "retry-now"
          ? "已触发立即重试"
          : action === "replay"
            ? "已创建重放投递"
            : "已取消投递",
      );
      closeDetail();
      await load(false);
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "操作失败");
      await refresh();
    } finally {
      setBusy(false);
    }
  };

  const runBatch = async (action: "replay" | "cancel") => {
    if (!checked.length) return;
    const ok = await confirm({
      title: action === "replay" ? "批量重放死信" : "批量取消死信",
      description: `确认${action === "replay" ? "重放" : "取消"}所选 ${checked.length} 条死信？`,
      confirmText: action === "replay" ? "重放所选" : "取消所选",
      destructive: action === "cancel",
    });
    if (!ok) return;
    setBusy(true);
    try {
      // 等待确认期间列表仍会刷新，不静默缩减或替换用户确认的目标。
      if (
        !checked.every((id) =>
          visibleItems.current.some(
            (item) => item.id === id && item.status === "dead",
          ),
        )
      ) {
        toast.error("死信列表已变化，请重新核对所选任务");
        return;
      }
      const result = await deliveryAPI.batch(checked, action);
      if (action === "replay") setReplays(result.delivery_ids);
      toast.success(
        action === "replay"
          ? `已重放 ${checked.length} 条死信`
          : `已取消 ${checked.length} 条死信`,
      );
      setChecked([]);
      await load(false);
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "批量操作失败");
    } finally {
      setBusy(false);
    }
  };

  const deliveryActions = (item: Delivery) => (
    <div className="inline-flex items-center gap-1.5 @max-[12rem]:flex-wrap">
      {item.status === "retry" && (
        <Button
          variant="outline"
          size="sm"
          disabled={busy}
          onClick={() => void runAction(item, "retry-now")}
        >
          立即重试
        </Button>
      )}
      {item.status === "dead" && (
        <Button
          variant="outline"
          size="sm"
          disabled={busy}
          onClick={() => void runAction(item, "replay")}
        >
          重放
        </Button>
      )}
      {["pending", "processing", "retry", "dead"].includes(item.status) && (
        <Button
          variant="destructive-outline"
          size="sm"
          disabled={busy}
          onClick={() => void runAction(item, "cancel")}
        >
          取消
        </Button>
      )}
    </div>
  );

  return (
    <section className="space-y-6">
      <PageHeader
        title={mode === "dead" ? "死信任务" : "投递任务"}
        description="跟踪外部通道的每次发送、重试退避与最终结果。"
        actions={
          <div className="inline-flex rounded-md border border-border bg-muted/60 p-0.5 text-xs">
            <button
              type="button"
              onClick={() => void navigate("/deliveries")}
              className={cn(
                "cursor-pointer rounded px-3 py-1 font-medium transition-colors",
                mode === "all"
                  ? "bg-card text-foreground shadow-2xs"
                  : "text-muted-foreground hover:text-foreground",
              )}
            >
              全部投递
            </button>
            <button
              type="button"
              onClick={() => void navigate("/dead-letters")}
              className={cn(
                "cursor-pointer rounded px-3 py-1 font-medium transition-colors",
                mode === "dead"
                  ? "bg-card text-foreground shadow-2xs"
                  : "text-muted-foreground hover:text-foreground",
              )}
            >
              死信队列
            </button>
          </div>
        }
      />

      <RecordFilters records={records} />

      <ErrorAlert message={error || detailError} />

      {replays.length > 0 && (
        <div
          role="status"
          className="flex flex-wrap items-center gap-3 rounded-lg border bg-card p-3 text-xs"
        >
          <span>新建重放任务</span>
          {replays.map((id, i) => (
            <Link
              key={id}
              to={`/deliveries?detail=${encodeURIComponent(id)}`}
              className="text-primary underline"
              title={id}
            >
              查看任务 {i + 1} · {id.slice(-6)}
            </Link>
          ))}
          <Button size="sm" variant="ghost" onClick={() => setReplays([])}>
            收起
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
            已选择 {checked.length} 条死信
          </span>
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={() => void runBatch("replay")}
            >
              <RotateCcw className="size-3.5" />
              重放所选
            </Button>
            <Button
              variant="destructive"
              size="sm"
              disabled={busy}
              onClick={() => void runBatch("cancel")}
            >
              <XCircle className="size-3.5" />
              取消所选
            </Button>
          </div>
        </div>
      )}

      {loading && items.length === 0 ? (
        <div className="space-y-2">
          {Array.from({ length: 5 }).map((_, i) => (
            <Skeleton key={i} className="h-14 w-full rounded-lg" />
          ))}
        </div>
      ) : items.length === 0 ? (
        <EmptyState
          icon={<Activity className="size-4" />}
          title="暂无投递任务"
          description="当前筛选条件下没有找到投递记录。"
        />
      ) : (
        <div className="nr-list">
          <table className="w-full text-left text-sm">
            <thead>
              <tr>
                {mode === "dead" && (
                  <th data-cell="select" className="w-10 px-3 py-2.5" />
                )}
                <th data-cell="headline" className="px-4 py-2.5 font-medium">
                  通道与提供方
                </th>
                <th data-cell="state" className="px-4 py-2.5 font-medium">
                  状态
                </th>
                <th data-cell="result" className="px-4 py-2.5 font-medium">
                  最近结果
                </th>
                <th data-cell="time" className="px-4 py-2.5 font-medium">
                  关键时间
                </th>
                <th data-cell="identity" className="px-4 py-2.5 font-medium">
                  消息 ID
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
              {items.map((item) => {
                const kt = keyTime(item);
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
                          aria-label={`选择 ${item.id}`}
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
                      <StatusBadge status={item.status} />
                      {item.device_status && (
                        <span className="mt-1 block text-xs text-muted-foreground">
                          设备 · {DEVICE_STATES[item.device_status]}
                        </span>
                      )}
                    </td>
                    <td data-cell="result" className="max-w-64 px-4 py-3">
                      <DeliveryResult item={item} />
                    </td>
                    <td
                      data-cell="time"
                      className="px-4 py-3 whitespace-nowrap"
                    >
                      <p className="text-caption text-muted-foreground">
                        {kt.label}
                      </p>
                      <time className="text-caption text-foreground tabular-nums">
                        {formatDate(kt.value)}
                      </time>
                    </td>
                    <td
                      data-cell="identity"
                      className="px-4 py-3 font-mono text-xs"
                    >
                      <Link
                        to={`/messages?detail=${encodeURIComponent(item.message_id)}`}
                        onClick={(e) => e.stopPropagation()}
                        onKeyDown={(e) => e.stopPropagation()}
                        title={`查看消息 ${item.message_id} 详情`}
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
                  投递详情
                </p>
                <DialogTitle>{selected.channel_name}</DialogTitle>
                <RecordID value={selected.id} />
              </DialogHeader>

              <div className="@container mt-3 space-y-4">
                <ErrorAlert message={detailError} />
                <dl className="grid grid-cols-1 gap-3 rounded-lg border border-border p-1.5 text-caption @min-[15rem]:grid-cols-2 @min-[15rem]:p-3.5 @lg:grid-cols-3">
                  <div>
                    <dt className="text-muted-foreground">状态</dt>
                    <dd className="mt-1">
                      <StatusBadge status={selected.status} />
                      {selected.device_status && (
                        <span className="mt-1 block text-xs text-muted-foreground">
                          设备 · {DEVICE_STATES[selected.device_status]}
                        </span>
                      )}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">投递类型</dt>
                    <dd className="mt-1 font-mono text-foreground">
                      {selected.provider_type} · {selected.kind}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">尝试次数</dt>
                    <dd className="mt-1 text-foreground tabular-nums">
                      {selected.attempt_count}/{selected.max_attempts}
                    </dd>
                  </div>
                  <div className="@lg:col-span-2">
                    <dt className="text-muted-foreground">消息 ID</dt>
                    <dd className="mt-1">
                      <Link
                        to={`/messages?detail=${encodeURIComponent(selected.message_id)}`}
                        title="查看对应消息详情"
                        className={ID_LINK_CLASS}
                      >
                        <code className="break-all">{selected.message_id}</code>
                        <ArrowUpRight className="size-3 shrink-0 opacity-70 transition-opacity group-hover:opacity-100" />
                      </Link>
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">重试策略</dt>
                    <dd className="mt-1 font-mono text-foreground">
                      {selected.retry_policy_id}
                    </dd>
                  </div>
                  {selected.replay_of_delivery_id && (
                    <div className="col-span-full">
                      <dt className="text-muted-foreground">重放来源</dt>
                      <dd className="mt-1">
                        <Link
                          to={`/deliveries?detail=${encodeURIComponent(selected.replay_of_delivery_id)}`}
                          title="查看原投递详情"
                          className={ID_LINK_CLASS}
                        >
                          <code className="break-all">
                            {selected.replay_of_delivery_id}
                          </code>
                          <ArrowUpRight className="size-3 shrink-0 opacity-70 transition-opacity group-hover:opacity-100" />
                        </Link>
                      </dd>
                    </div>
                  )}
                </dl>

                {hasDeliveryError(selected) && (
                  <ErrorAlert
                    message={`${selected.last_error_code ? `[${selected.last_error_code}] ` : ""}${selected.last_error_message || "投递失败"}`}
                  />
                )}

                <div className="space-y-2">
                  <h3 className="text-xs font-semibold text-foreground">
                    尝试记录
                  </h3>
                  {detailLoading && !selected.attempts?.length ? (
                    <Skeleton className="h-16 w-full" />
                  ) : selected.attempts?.length ? (
                    <div className="divide-y divide-border rounded-lg border border-border">
                      {selected.attempts.map((a) => (
                        <div
                          key={a.id}
                          className="space-y-1 px-2 py-2.5 text-xs @min-[15rem]:px-3.5"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex flex-wrap items-center gap-2">
                              <span className="font-mono font-semibold text-foreground tabular-nums">
                                #{a.attempt_no}
                              </span>
                              <StatusBadge status={a.outcome} />
                              <span className="text-caption text-muted-foreground tabular-nums">
                                {formatDate(a.started_at)} ·{" "}
                                {a.duration_ms == null
                                  ? "—"
                                  : a.duration_ms + " ms"}
                              </span>
                            </div>
                            <Badge variant="outline" className="font-mono">
                              HTTP {a.http_status ?? "-"}
                            </Badge>
                          </div>
                          {a.agent_id && (
                            <p className="text-caption text-muted-foreground wrap-anywhere">
                              节点 {a.agent_id}{" "}
                              {a.provider_duration_ms != null &&
                                a.duration_ms != null && (
                                  <>
                                    {" "}
                                    · 平台 {a.provider_duration_ms} ms ·
                                    调度与通信{" "}
                                    {Math.max(
                                      0,
                                      a.duration_ms - a.provider_duration_ms,
                                    )}{" "}
                                    ms
                                  </>
                                )}
                            </p>
                          )}
                          {(a.provider_code || a.error_message) && (
                            <p className="text-caption text-muted-foreground">
                              {a.provider_code && (
                                <code>{a.provider_code} </code>
                              )}
                              {a.error_message}
                            </p>
                          )}
                        </div>
                      ))}
                    </div>
                  ) : (
                    <p className="text-xs text-muted-foreground">
                      暂无尝试记录
                    </p>
                  )}
                </div>
                {!detailLoading && !detailError && (
                  <div className="flex justify-end">
                    {deliveryActions(selected)}
                  </div>
                )}
              </div>
            </>
          ) : (
            <div className="space-y-4 py-2">
              <DialogHeader>
                <p className="text-caption font-medium text-muted-foreground">
                  投递详情
                </p>
                <DialogTitle>正在加载投递详情...</DialogTitle>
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
