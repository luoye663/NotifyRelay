import * as React from "react";
import { Link, useLocation, useNavigate, useSearchParams } from "react-router";
import {
  Activity,
  ArrowUpRight,
  ChevronLeft,
  ChevronRight,
  RotateCcw,
  XCircle,
} from "lucide-react";
import { toast } from "sonner";
import { APIError } from "@/api/client";
import { deliveryAPI, type Delivery } from "@/api/tokens-deliveries-digests";
import { useConfirm } from "@/contexts/confirm";
import { useEventInvalidation } from "@/hooks/use-event-invalidation";
import {
  datetimeLocalFromMillis,
  displayStatus,
  formatDate,
  millisFromDatetimeLocal,
  truncateText,
} from "@/lib/format";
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
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect } from "@/components/ui/select";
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
const STATUSES = [
  "pending",
  "processing",
  "retry",
  "succeeded",
  "dead",
  "cancelled",
  "skipped",
];

const ID_LINK_CLASS =
  "group inline-flex max-w-full items-center gap-1 font-mono text-indigo-600 underline-offset-4 transition-colors hover:text-indigo-700 hover:underline focus-visible:rounded-xs focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring dark:text-blue-400 dark:hover:text-blue-300";

function hasDeliveryError(item: Delivery) {
  if (item.status === "succeeded") return false;
  return Boolean(item.last_error_code || item.last_error_message);
}

function resultLabel(item: Delivery) {
  if (item.last_http_status) return `HTTP ${item.last_http_status}`;
  if (item.status !== "succeeded" && item.last_error_code)
    return item.last_error_code;
  return (
    {
      succeeded: "发送成功",
      pending: "等待发送",
      processing: "正在发送",
      retry: "等待重试",
      cancelled: "已取消",
      skipped: "已跳过",
      dead: "投递失败",
    }[item.status] ?? "-"
  );
}

function resultDetail(item: Delivery) {
  if (item.status === "succeeded") return "";
  const parts = [];
  if (item.last_http_status && item.last_error_code)
    parts.push(item.last_error_code);
  if (item.last_error_message) parts.push(item.last_error_message);
  return truncateText(parts.join(" · "), 48);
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
  const [searchParams, setSearchParams] = useSearchParams();
  const confirm = useConfirm();

  const mode: "all" | "dead" =
    location.pathname === "/dead-letters" ? "dead" : initialMode;

  const [items, setItems] = React.useState<Delivery[]>([]);
  const [selected, setSelected] = React.useState<Delivery | null>(null);
  const [checked, setChecked] = React.useState<string[]>([]);
  const [busy, setBusy] = React.useState(false);
  const [loading, setLoading] = React.useState(true);
  const [detailLoading, setDetailLoading] = React.useState(false);
  const [error, setError] = React.useState("");
  const [detailError, setDetailError] = React.useState("");
  const [nextCursor, setNextCursor] = React.useState("");
  const [previous, setPrevious] = React.useState<string[]>([]);

  const statusParam = searchParams.get("status") ?? "";
  const channelParam = searchParams.get("channel") ?? "";
  const providerParam = searchParams.get("provider") ?? "";
  const messageIdParam = searchParams.get("message_id") ?? "";
  const fromMsParam = searchParams.get("from_ms") ?? "";
  const toMsParam = searchParams.get("to_ms") ?? "";
  const cursorParam = searchParams.get("cursor") ?? "";
  const detailId = searchParams.get("detail") ?? "";

  const [status, setStatus] = React.useState(statusParam);
  const [channel, setChannel] = React.useState(channelParam);
  const [provider, setProvider] = React.useState(providerParam);
  const [messageId, setMessageId] = React.useState(messageIdParam);
  const [fromLocal, setFromLocal] = React.useState(
    datetimeLocalFromMillis(fromMsParam),
  );
  const [toLocal, setToLocal] = React.useState(
    datetimeLocalFromMillis(toMsParam),
  );

  const listControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );
  const detailControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );
  const itemsRef = React.useRef<Delivery[]>([]);
  itemsRef.current = items;
  const selectedRef = React.useRef<Delivery | null>(null);
  selectedRef.current = selected;

  const activeFilters = React.useMemo(
    () => ({
      status: statusParam,
      channel: channelParam,
      provider: providerParam,
      message_id: messageIdParam,
      from_ms: fromMsParam,
      to_ms: toMsParam,
      cursor: cursorParam,
    }),
    [
      statusParam,
      channelParam,
      providerParam,
      messageIdParam,
      fromMsParam,
      toMsParam,
      cursorParam,
    ],
  );

  React.useEffect(() => {
    setStatus(activeFilters.status);
    setChannel(activeFilters.channel);
    setProvider(activeFilters.provider);
    setMessageId(activeFilters.message_id);
    setFromLocal(datetimeLocalFromMillis(activeFilters.from_ms));
    setToLocal(datetimeLocalFromMillis(activeFilters.to_ms));
    setChecked([]);
  }, [mode, activeFilters]);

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
        const currentSelected = selectedRef.current;
        if (
          currentSelected &&
          (["pending", "processing", "retry"].includes(
            currentSelected.status,
          ) ||
            currentSelected.device_status === "enqueued" ||
            currentSelected.device_status === "received")
        ) {
          const detail = await deliveryAPI.get(
            currentSelected.id,
            controller.signal,
            !showLoading,
          );
          if (
            !controller.signal.aborted &&
            selectedRef.current?.id === currentSelected.id
          ) {
            setSelected(detail);
          }
        }
      } catch (reason) {
        if (controller.signal.aborted) return;
        setError(reason instanceof Error ? reason.message : "无法加载投递任务");
      } finally {
        if (listControllerRef.current === controller) {
          listControllerRef.current = undefined;
        }
        setLoading(false);
      }
    },
    [mode, activeFilters],
  );

  const connected = useEventInvalidation(() => load(false), {
    events: ["delivery.updated", "channel.test.updated"],
    refreshOnInitialOpen: false,
  });

  React.useEffect(() => {
    void load(true);
    return () => {
      listControllerRef.current?.abort();
    };
  }, [load]);

  React.useEffect(() => {
    detailControllerRef.current?.abort();
    if (!detailId) {
      setDetailLoading(false);
      setSelected(null);
      return;
    }
    const controller = new AbortController();
    detailControllerRef.current = controller;
    setDetailError("");
    const preview =
      itemsRef.current.find((item) => item.id === detailId) ??
      (selectedRef.current?.id === detailId ? selectedRef.current : null);
    setSelected(preview);
    setDetailLoading(true);
    void (async () => {
      try {
        const detail = await deliveryAPI.get(detailId, controller.signal);
        if (controller.signal.aborted) return;
        setSelected(detail);
      } catch (reason) {
        if (controller.signal.aborted) return;
        setSelected(null);
        setDetailError(
          reason instanceof APIError && reason.status === 404
            ? `未找到投递记录 ${detailId}，可能已被清理或不存在。`
            : reason instanceof Error
              ? reason.message
              : "无法加载投递详情",
        );
        setSearchParams(
          (prev) => {
            if (prev.get("detail") !== detailId) return prev;
            const next = new URLSearchParams(prev);
            next.delete("detail");
            return next;
          },
          { replace: true },
        );
      } finally {
        if (detailControllerRef.current === controller) {
          detailControllerRef.current = undefined;
          setDetailLoading(false);
        }
      }
    })();
    return () => {
      controller.abort();
    };
  }, [detailId, setSearchParams]);

  // Fallback polling when SSE disconnected
  React.useEffect(() => {
    if (connected) return;
    let active = true;
    let timer = 0;
    const schedule = () => {
      window.clearTimeout(timer);
      if (!active || document.hidden) return;
      timer = window.setTimeout(async () => {
        if (!active || document.hidden) return;
        await load(false);
        schedule();
      }, 5000);
    };
    const onVisibility = () => {
      if (document.hidden) window.clearTimeout(timer);
      else if (active) void load(false).then(schedule);
    };
    document.addEventListener("visibilitychange", onVisibility);
    schedule();
    return () => {
      active = false;
      window.clearTimeout(timer);
      document.removeEventListener("visibilitychange", onVisibility);
    };
  }, [connected, load]);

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

  const hasFilters = Boolean(
    status || channel || provider || messageId || fromLocal || toLocal,
  );

  const applyFilters = (e?: React.FormEvent, cursorOverride?: string) => {
    e?.preventDefault();
    const fromMs = millisFromDatetimeLocal(fromLocal);
    const toMs = millisFromDatetimeLocal(toLocal);
    if (fromMs && toMs && Number(fromMs) > Number(toMs)) {
      setError("开始时间不能晚于结束时间");
      return;
    }
    setError("");
    setDetailError("");
    const nextParams = new URLSearchParams();
    const entries: Record<string, string> = {
      status,
      channel,
      provider,
      message_id: messageId.trim(),
      from_ms: fromMs,
      to_ms: toMs,
      cursor: cursorOverride ?? "",
    };
    if (cursorOverride === undefined) setPrevious([]);
    for (const [k, v] of Object.entries(entries)) {
      if (v) nextParams.set(k, v);
    }
    setSearchParams(nextParams, { replace: true });
  };

  const clearFilters = () => {
    setStatus("");
    setChannel("");
    setProvider("");
    setMessageId("");
    setFromLocal("");
    setToLocal("");
    setDetailError("");
    setPrevious([]);
    setSearchParams({}, { replace: true });
  };

  const openDetail = (item: Delivery) => {
    setDetailError("");
    setSelected(item);
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        next.set("detail", item.id);
        return next;
      },
      { replace: true },
    );
  };

  const closeDetail = React.useCallback(() => {
    detailControllerRef.current?.abort();
    setDetailLoading(false);
    setSelected(null);
    setSearchParams(
      (prev) => {
        if (!prev.has("detail")) return prev;
        const next = new URLSearchParams(prev);
        next.delete("detail");
        return next;
      },
      { replace: true },
    );
  }, [setSearchParams]);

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
      await deliveryAPI.action(item.id, action);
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
      await deliveryAPI.batch(checked, action);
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

  return (
    <section className="space-y-6">
      <PageHeader
        eyebrow={
          mode === "dead" ? "运行记录 / 死信任务" : "运行记录 / 投递任务"
        }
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

      <form
        onSubmit={(e) => applyFilters(e)}
        className="grid grid-cols-1 gap-3 rounded-lg border border-border bg-card p-3.5 sm:grid-cols-2 lg:grid-cols-4"
      >
        <div className="space-y-1">
          <Label htmlFor="del-status">状态</Label>
          <NativeSelect
            id="del-status"
            value={status}
            onChange={(e) => setStatus(e.target.value)}
          >
            <option value="">全部状态</option>
            {STATUSES.map((v) => (
              <option key={v} value={v}>
                {displayStatus(v)}
              </option>
            ))}
          </NativeSelect>
        </div>
        <div className="space-y-1">
          <Label htmlFor="del-ch">通道 ID</Label>
          <Input
            id="del-ch"
            maxLength={128}
            className="font-mono text-xs"
            value={channel}
            onChange={(e) => setChannel(e.target.value)}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor="del-prov">服务提供方</Label>
          <Input
            id="del-prov"
            maxLength={64}
            className="font-mono text-xs"
            value={provider}
            onChange={(e) => setProvider(e.target.value)}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor="del-msg">消息 ID</Label>
          <Input
            id="del-msg"
            maxLength={128}
            placeholder="按消息 ID 筛选"
            className="font-mono text-xs"
            value={messageId}
            onChange={(e) => setMessageId(e.target.value)}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor="del-from">开始时间</Label>
          <Input
            id="del-from"
            type="datetime-local"
            value={fromLocal}
            onChange={(e) => setFromLocal(e.target.value)}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor="del-to">结束时间</Label>
          <Input
            id="del-to"
            type="datetime-local"
            value={toLocal}
            onChange={(e) => setToLocal(e.target.value)}
          />
        </div>
        <div className="flex items-end gap-2">
          <Button type="submit" className="flex-1 sm:flex-none">
            筛选
          </Button>
          {hasFilters && (
            <Button type="button" variant="outline" onClick={clearFilters}>
              清除
            </Button>
          )}
        </div>
      </form>

      <ErrorAlert message={error || detailError} />

      {mode === "dead" && errorGroups.length > 0 && (
        <div className="flex flex-wrap items-center gap-2">
          {errorGroups.map(([code, count]) => (
            <Badge
              key={code}
              variant="danger"
              className="font-mono tabular-nums"
            >
              <strong>{count}</strong> {code}
            </Badge>
          ))}
        </div>
      )}

      {mode === "dead" && checked.length > 0 && (
        <div className="flex items-center justify-between rounded-lg border border-border bg-card px-4 py-2.5">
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
        <div className="overflow-x-auto rounded-lg border border-border bg-card dark:shadow-[var(--shadow-card)]">
          <table className="w-full text-left text-sm">
            <thead className="border-b border-border bg-muted/65 text-[11px] font-semibold tracking-wider text-muted-foreground uppercase">
              <tr>
                {mode === "dead" && <th className="w-10 px-3 py-2.5" />}
                <th className="px-4 py-2.5 font-medium">通道与提供方</th>
                <th className="px-4 py-2.5 font-medium">状态</th>
                <th className="px-4 py-2.5 font-medium">最近结果</th>
                <th className="px-4 py-2.5 font-medium">关键时间</th>
                <th className="px-4 py-2.5 font-medium">消息 ID</th>
                <th className="px-4 py-2.5 text-right font-medium">操作</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {items.map((item) => {
                const kt = keyTime(item);
                const detail = resultDetail(item);
                return (
                  <tr
                    key={item.id}
                    tabIndex={0}
                    onClick={() => openDetail(item)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" || e.key === " ") {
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
                    <td className="px-4 py-3">
                      <p className="font-medium text-foreground">
                        {item.channel_name}
                      </p>
                      <p className="mt-0.5 font-mono text-[11px] text-muted-foreground tabular-nums">
                        {item.provider_type} · {item.kind} ·{" "}
                        {item.attempt_count}/{item.max_attempts}
                      </p>
                    </td>
                    <td className="px-4 py-3">
                      <StatusBadge status={item.status} />
                      {item.device_status && (
                        <span className="mt-1 block text-xs text-muted-foreground">
                          设备 · {DEVICE_STATES[item.device_status]}
                        </span>
                      )}
                    </td>
                    <td className="max-w-[220px] px-4 py-3">
                      <p className="font-mono text-xs font-medium text-foreground">
                        {resultLabel(item)}
                      </p>
                      {detail && (
                        <p
                          title={detail}
                          className="truncate text-[11px] text-muted-foreground"
                        >
                          {detail}
                        </p>
                      )}
                    </td>
                    <td className="px-4 py-3 whitespace-nowrap">
                      <p className="text-[11px] text-muted-foreground">
                        {kt.label}
                      </p>
                      <time className="font-mono text-xs text-foreground tabular-nums">
                        {formatDate(kt.value)}
                      </time>
                    </td>
                    <td className="px-4 py-3 font-mono text-xs">
                      <Link
                        to={`/messages?detail=${encodeURIComponent(item.message_id)}`}
                        onClick={(e) => e.stopPropagation()}
                        onKeyDown={(e) => e.stopPropagation()}
                        title={`查看消息 ${item.message_id} 详情`}
                        className={ID_LINK_CLASS}
                      >
                        <code>{item.message_id}</code>
                        <ArrowUpRight className="size-3 shrink-0 opacity-70 transition-opacity group-hover:opacity-100" />
                      </Link>
                    </td>
                    <td
                      className="px-4 py-3 text-right"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <div className="inline-flex items-center gap-1.5">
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
                        {["pending", "processing", "retry", "dead"].includes(
                          item.status,
                        ) && (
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
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      <div className="flex items-center justify-end gap-2">
        <Button
          variant="outline"
          size="sm"
          disabled={previous.length === 0}
          onClick={() => {
            const copy = [...previous];
            const prevCursor = copy.pop() ?? "";
            setPrevious(copy);
            applyFilters(undefined, prevCursor);
          }}
        >
          <ChevronLeft className="size-3.5" />
          上一页
        </Button>
        <Button
          variant="outline"
          size="sm"
          disabled={!nextCursor}
          onClick={() => {
            setPrevious((p) => [...p, activeFilters.cursor]);
            applyFilters(undefined, nextCursor);
          }}
        >
          下一页
          <ChevronRight className="size-3.5" />
        </Button>
      </div>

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
                <p className="text-[11px] font-medium text-muted-foreground">
                  投递详情
                </p>
                <DialogTitle>{selected.channel_name}</DialogTitle>
                <code className="text-xs text-muted-foreground">
                  {selected.id}
                </code>
              </DialogHeader>

              <div className="mt-3 space-y-4">
                <dl className="grid grid-cols-2 gap-3 rounded-lg border border-border p-3.5 text-xs sm:grid-cols-3">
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
                    <dd className="mt-1 font-mono text-foreground tabular-nums">
                      {selected.attempt_count}/{selected.max_attempts}
                    </dd>
                  </div>
                  <div className="sm:col-span-2">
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
                    <dd className="mt-1 truncate font-mono text-foreground">
                      {selected.retry_policy_id}
                    </dd>
                  </div>
                  {selected.replay_of_delivery_id && (
                    <div className="sm:col-span-3">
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
                          className="space-y-1 px-3.5 py-2.5 text-xs"
                        >
                          <div className="flex flex-wrap items-center justify-between gap-2">
                            <div className="flex items-center gap-2">
                              <span className="font-mono font-semibold text-foreground tabular-nums">
                                #{a.attempt_no}
                              </span>
                              <StatusBadge status={a.outcome} />
                              <span className="font-mono text-[11px] text-muted-foreground tabular-nums">
                                {formatDate(a.started_at)} ·{" "}
                                {a.duration_ms ?? 0}ms
                              </span>
                            </div>
                            <Badge variant="outline" className="font-mono">
                              HTTP {a.http_status ?? "-"}
                            </Badge>
                          </div>
                          {(a.provider_code || a.error_message) && (
                            <p className="font-mono text-[11px] text-muted-foreground">
                              {a.provider_code} {a.error_message}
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
              </div>
            </>
          ) : (
            <div className="space-y-4 py-2">
              <DialogHeader>
                <p className="text-[11px] font-medium text-muted-foreground">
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
