import * as React from "react";
import { Link, useSearchParams } from "react-router";
import {
  ArrowUpRight,
  ChevronLeft,
  ChevronRight,
  MessageSquareText,
} from "lucide-react";
import { toast } from "sonner";
import { APIError } from "@/api/client";
import { managementAPI, type MessageItem } from "@/api/management";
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
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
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

const STATUSES = [
  "accepted",
  "routed",
  "aggregated",
  "no_route",
  "completed",
  "partial",
  "failed",
  "cancelled",
];
const LEVELS = ["debug", "info", "success", "warning", "error", "critical"];

const ID_LINK_CLASS =
  "group inline-flex max-w-full items-center gap-1 font-mono text-indigo-600 underline-offset-4 transition-colors hover:text-indigo-700 hover:underline focus-visible:rounded-xs focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring dark:text-blue-400 dark:hover:text-blue-300";

export function MessagesPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const confirm = useConfirm();

  const [items, setItems] = React.useState<MessageItem[]>([]);
  const [selected, setSelected] = React.useState<MessageItem | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [detailLoading, setDetailLoading] = React.useState(false);
  const [error, setError] = React.useState("");
  const [detailError, setDetailError] = React.useState("");
  const [nextCursor, setNextCursor] = React.useState("");
  const [previous, setPrevious] = React.useState<string[]>([]);

  const qParam = searchParams.get("q") ?? "";
  const statusParam = searchParams.get("status") ?? "";
  const levelParam = searchParams.get("level") ?? "";
  const sourceParam = searchParams.get("source") ?? "";
  const routeKeyParam = searchParams.get("route_key") ?? "";
  const fromMsParam = searchParams.get("from_ms") ?? "";
  const toMsParam = searchParams.get("to_ms") ?? "";
  const cursorParam = searchParams.get("cursor") ?? "";
  const detailId = searchParams.get("detail") ?? "";

  const [q, setQ] = React.useState(qParam);
  const [status, setStatus] = React.useState(statusParam);
  const [level, setLevel] = React.useState(levelParam);
  const [source, setSource] = React.useState(sourceParam);
  const [routeKey, setRouteKey] = React.useState(routeKeyParam);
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
  const itemsRef = React.useRef<MessageItem[]>([]);
  itemsRef.current = items;
  const selectedRef = React.useRef<MessageItem | null>(null);
  selectedRef.current = selected;

  const activeFilters = React.useMemo(
    () => ({
      q: qParam,
      status: statusParam,
      level: levelParam,
      source: sourceParam,
      route_key: routeKeyParam,
      from_ms: fromMsParam,
      to_ms: toMsParam,
      cursor: cursorParam,
    }),
    [
      qParam,
      statusParam,
      levelParam,
      sourceParam,
      routeKeyParam,
      fromMsParam,
      toMsParam,
      cursorParam,
    ],
  );

  React.useEffect(() => {
    setQ(activeFilters.q);
    setStatus(activeFilters.status);
    setLevel(activeFilters.level);
    setSource(activeFilters.source);
    setRouteKey(activeFilters.route_key);
    setFromLocal(datetimeLocalFromMillis(activeFilters.from_ms));
    setToLocal(datetimeLocalFromMillis(activeFilters.to_ms));
  }, [activeFilters]);

  const hasFilters = Boolean(
    q || status || level || source || routeKey || fromLocal || toLocal,
  );

  const load = React.useCallback(
    async (showLoading = true) => {
      listControllerRef.current?.abort();
      const controller = new AbortController();
      listControllerRef.current = controller;
      if (showLoading) setLoading(true);
      try {
        const page = await managementAPI.messages(
          activeFilters,
          controller.signal,
          !showLoading,
        );
        if (controller.signal.aborted) return;
        setItems(page.items);
        setNextCursor(page.next_cursor ?? "");
        setError("");
      } catch (reason) {
        if (controller.signal.aborted) return;
        setError(reason instanceof Error ? reason.message : "无法加载消息");
      } finally {
        if (listControllerRef.current === controller) {
          listControllerRef.current = undefined;
        }
        setLoading(false);
      }
    },
    [activeFilters],
  );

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
        const detail = await managementAPI.message(detailId, controller.signal);
        if (controller.signal.aborted) return;
        setSelected(detail);
      } catch (reason) {
        if (controller.signal.aborted) return;
        setSelected(null);
        setDetailError(
          reason instanceof APIError && reason.status === 404
            ? `未找到消息 ${detailId}，可能已被清理或不存在。`
            : reason instanceof Error
              ? reason.message
              : "无法加载消息详情",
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

  useEventInvalidation(() => load(false), {
    events: ["delivery.updated", "queue.stats.updated"],
    refreshOnInitialOpen: false,
  });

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
      q,
      status,
      level,
      source,
      route_key: routeKey,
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
    setQ("");
    setStatus("");
    setLevel("");
    setSource("");
    setRouteKey("");
    setFromLocal("");
    setToLocal("");
    setDetailError("");
    setPrevious([]);
    setSearchParams({}, { replace: true });
  };

  const detailHref = (id: string) => {
    const next = new URLSearchParams(searchParams);
    next.set("detail", id);
    return `/messages?${next.toString()}`;
  };

  const openDetail = (item: MessageItem) => {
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

  const cancelSelected = async () => {
    if (!selected) return;
    const ok = await confirm({
      title: "取消消息",
      description: "确认取消此消息及尚未处理的投递？已发送内容不会撤回。",
      confirmText: "取消消息",
      destructive: true,
    });
    if (!ok) return;
    try {
      await managementAPI.cancelMessage(selected.id);
      toast.success("消息已取消");
      closeDetail();
      await load(true);
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "取消失败");
    }
  };

  return (
    <section className="space-y-6">
      <PageHeader
        eyebrow="运行记录 / 消息记录"
        title="消息记录"
        description="检查接入消息如何进入路由，以及最终产生的投递与摘要目标。"
      />

      <form
        onSubmit={(e) => applyFilters(e)}
        className="grid grid-cols-1 gap-3 rounded-lg border border-border bg-card p-3.5 sm:grid-cols-2 lg:grid-cols-4"
      >
        <div className="space-y-1">
          <Label htmlFor="msg-q">关键词</Label>
          <Input
            id="msg-q"
            maxLength={200}
            placeholder="标题、正文或来源"
            value={q}
            onChange={(e) => setQ(e.target.value)}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor="msg-status">状态</Label>
          <NativeSelect
            id="msg-status"
            value={status}
            onChange={(e) => setStatus(e.target.value)}
          >
            <option value="">全部状态</option>
            {STATUSES.map((s) => (
              <option key={s} value={s}>
                {displayStatus(s)}
              </option>
            ))}
          </NativeSelect>
        </div>
        <div className="space-y-1">
          <Label htmlFor="msg-level">级别</Label>
          <NativeSelect
            id="msg-level"
            value={level}
            onChange={(e) => setLevel(e.target.value)}
          >
            <option value="">全部级别</option>
            {LEVELS.map((l) => (
              <option key={l} value={l}>
                {displayStatus(l)}
              </option>
            ))}
          </NativeSelect>
        </div>
        <div className="space-y-1">
          <Label htmlFor="msg-source">来源</Label>
          <Input
            id="msg-source"
            placeholder="来源"
            value={source}
            onChange={(e) => setSource(e.target.value)}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor="msg-route">路由键</Label>
          <Input
            id="msg-route"
            placeholder="路由键"
            className="font-mono text-xs"
            value={routeKey}
            onChange={(e) => setRouteKey(e.target.value)}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor="msg-from">开始时间</Label>
          <Input
            id="msg-from"
            type="datetime-local"
            value={fromLocal}
            onChange={(e) => setFromLocal(e.target.value)}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor="msg-to">结束时间</Label>
          <Input
            id="msg-to"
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

      {loading && items.length === 0 ? (
        <div className="space-y-2">
          {Array.from({ length: 5 }).map((_, i) => (
            <Skeleton key={i} className="h-14 w-full rounded-lg" />
          ))}
        </div>
      ) : items.length === 0 ? (
        <EmptyState
          icon={<MessageSquareText className="size-4" />}
          title="没有匹配消息"
          description="尝试放宽时间范围或清除筛选条件。"
        />
      ) : (
        <div className="overflow-x-auto rounded-lg border border-border bg-card dark:shadow-[var(--shadow-card)]">
          <table className="w-full text-left text-sm">
            <thead className="border-b border-border bg-muted/65 text-[11px] font-semibold tracking-wider whitespace-nowrap text-muted-foreground uppercase">
              <tr>
                <th className="px-4 py-2.5 font-medium">级别</th>
                <th className="px-4 py-2.5 font-medium">消息</th>
                <th className="px-4 py-2.5 font-medium">来源</th>
                <th className="px-4 py-2.5 font-medium normal-case">Token</th>
                <th className="px-4 py-2.5 font-medium">调用者 IP</th>
                <th className="px-4 py-2.5 font-medium">状态</th>
                <th className="px-4 py-2.5 font-medium">接入时间</th>
                <th className="px-4 py-2.5 font-medium">消息 ID</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {items.map((item) => (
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
                  <td className="px-4 py-3">
                    <StatusBadge status={item.level} />
                  </td>
                  <td className="max-w-64 min-w-44 px-4 py-3 2xl:max-w-md">
                    <p className="truncate font-medium text-foreground">
                      {item.title || "(无标题)"}
                    </p>
                    <p className="mt-0.5 truncate text-xs text-muted-foreground">
                      {truncateText(item.content, 110) || "-"}
                    </p>
                  </td>
                  <td
                    className="max-w-36 truncate px-4 py-3 text-xs text-muted-foreground"
                    title={item.source}
                  >
                    {item.source || "-"}
                  </td>
                  <td
                    className="max-w-40 truncate px-4 py-3 text-xs"
                    title={item.token_name}
                  >
                    {item.token_name || "-"}
                  </td>
                  <td className="px-4 py-3 font-mono text-xs whitespace-nowrap text-muted-foreground">
                    {item.caller_ip || "-"}
                  </td>
                  <td className="px-4 py-3">
                    <StatusBadge status={item.status} />
                  </td>
                  <td className="px-4 py-3 font-mono text-xs whitespace-nowrap text-muted-foreground tabular-nums">
                    {formatDate(item.created_at)}
                  </td>
                  <td className="px-4 py-3 font-mono text-xs">
                    <Link
                      to={detailHref(item.id)}
                      replace
                      onClick={(e) => e.stopPropagation()}
                      onKeyDown={(e) => e.stopPropagation()}
                      title="查看消息详情"
                      className={ID_LINK_CLASS}
                    >
                      <code>{item.id}</code>
                      <ArrowUpRight className="size-3 shrink-0 opacity-70 transition-opacity group-hover:opacity-100" />
                    </Link>
                  </td>
                </tr>
              ))}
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
        <DialogContent className="max-w-3xl">
          {selected ? (
            <>
              <DialogHeader>
                <p className="text-[11px] font-medium text-muted-foreground">
                  消息详情
                </p>
                <DialogTitle>{selected.title || "(无标题)"}</DialogTitle>
                <code className="text-xs text-muted-foreground">
                  {selected.id}
                </code>
              </DialogHeader>

              <div className="mt-3 space-y-4">
                <div className="rounded-lg border border-border bg-muted/30 p-3.5 text-sm leading-relaxed whitespace-pre-wrap text-foreground">
                  {selected.content}
                </div>

                <dl className="grid grid-cols-2 gap-3 rounded-lg border border-border p-3.5 text-xs sm:grid-cols-4">
                  <div>
                    <dt className="text-muted-foreground">状态</dt>
                    <dd className="mt-1">
                      <StatusBadge status={selected.status} />
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">来源</dt>
                    <dd className="mt-1 font-medium text-foreground">
                      {selected.source || "-"}
                    </dd>
                  </div>
                  {selected.group_key && (
                    <div>
                      <dt className="text-muted-foreground">客户端分组键</dt>
                      <dd className="mt-1 font-mono wrap-anywhere text-foreground">
                        {selected.group_key}
                      </dd>
                    </div>
                  )}
                  <div>
                    <dt className="text-muted-foreground">路由键</dt>
                    <dd className="mt-1 font-mono text-foreground">
                      {selected.route_key || "-"}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">请求 ID</dt>
                    <dd className="mt-1 truncate font-mono text-foreground">
                      {selected.request_id}
                    </dd>
                  </div>
                  <div className="col-span-2">
                    <dt className="text-muted-foreground">Token</dt>
                    <dd className="mt-1 font-medium wrap-anywhere text-foreground">
                      {selected.token_name || "-"}
                    </dd>
                  </div>
                  <div className="col-span-2">
                    <dt className="text-muted-foreground">调用者 IP</dt>
                    <dd className="mt-1 font-mono wrap-anywhere text-foreground">
                      {selected.caller_ip || "-"}
                    </dd>
                  </div>
                </dl>

                <div className="space-y-2">
                  <div className="flex items-center justify-between gap-2">
                    <h3 className="text-xs font-semibold text-foreground">
                      关联投递
                    </h3>
                    {Boolean(selected.deliveries?.length) && (
                      <Link
                        to={`/deliveries?message_id=${encodeURIComponent(selected.id)}`}
                        className="inline-flex items-center gap-1 text-xs font-medium text-indigo-600 underline-offset-4 transition-colors hover:text-indigo-700 hover:underline dark:text-blue-400 dark:hover:text-blue-300"
                      >
                        在投递列表查看
                        <ArrowUpRight className="size-3 shrink-0" />
                      </Link>
                    )}
                  </div>
                  {detailLoading && !selected.deliveries?.length ? (
                    <Skeleton className="h-12 w-full" />
                  ) : selected.deliveries?.length ? (
                    <div className="divide-y divide-border rounded-lg border border-border">
                      {selected.deliveries.map((d) => {
                        const deliveryId = String(d.id);
                        const deliveryStatus = String(d.status);
                        const targetPath =
                          deliveryStatus === "dead"
                            ? "/dead-letters"
                            : "/deliveries";
                        return (
                          <Link
                            key={deliveryId}
                            to={`${targetPath}?detail=${encodeURIComponent(deliveryId)}`}
                            className="group flex items-center justify-between gap-3 px-3 py-2 text-xs transition-colors hover:bg-muted/60 focus-visible:bg-muted/60 focus-visible:outline-none"
                          >
                            <span className="inline-flex min-w-0 items-center gap-1 font-mono text-indigo-600 underline-offset-4 group-hover:text-indigo-700 group-hover:underline dark:text-blue-400 dark:group-hover:text-blue-300">
                              <code className="truncate">{deliveryId}</code>
                              <ArrowUpRight className="size-3 shrink-0 opacity-70 transition-opacity group-hover:opacity-100" />
                            </span>
                            <span className="shrink-0 font-medium text-foreground">
                              {String(d.channel_name)}
                            </span>
                            <StatusBadge status={deliveryStatus} />
                          </Link>
                        );
                      })}
                    </div>
                  ) : (
                    <p className="text-xs text-muted-foreground">无直接投递</p>
                  )}
                </div>

                <div className="space-y-2">
                  <h3 className="text-xs font-semibold text-foreground">
                    摘要目标
                  </h3>
                  <pre className="max-h-48 overflow-auto rounded-lg border border-border bg-zinc-950 p-3 font-mono text-xs text-zinc-100">
                    {JSON.stringify(selected.digest_targets ?? [], null, 2)}
                  </pre>
                </div>

                {["accepted", "routed", "no_route"].includes(
                  selected.status,
                ) && (
                  <DialogFooter>
                    <Button
                      variant="destructive"
                      size="sm"
                      onClick={() => void cancelSelected()}
                    >
                      取消消息
                    </Button>
                  </DialogFooter>
                )}
              </div>
            </>
          ) : (
            <div className="space-y-4 py-2">
              <DialogHeader>
                <p className="text-[11px] font-medium text-muted-foreground">
                  消息详情
                </p>
                <DialogTitle>正在加载消息详情...</DialogTitle>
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
