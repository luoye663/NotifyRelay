import * as React from "react";
import { useSearchParams } from "react-router";
import { ChevronLeft, ChevronRight, MessageSquareText } from "lucide-react";
import { toast } from "sonner";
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

  const [q, setQ] = React.useState(searchParams.get("q") ?? "");
  const [status, setStatus] = React.useState(searchParams.get("status") ?? "");
  const [level, setLevel] = React.useState(searchParams.get("level") ?? "");
  const [source, setSource] = React.useState(searchParams.get("source") ?? "");
  const [routeKey, setRouteKey] = React.useState(
    searchParams.get("route_key") ?? "",
  );
  const [fromLocal, setFromLocal] = React.useState(
    datetimeLocalFromMillis(searchParams.get("from_ms") ?? ""),
  );
  const [toLocal, setToLocal] = React.useState(
    datetimeLocalFromMillis(searchParams.get("to_ms") ?? ""),
  );

  const listControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );
  const detailControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );

  const activeFilters = React.useMemo(
    () => ({
      q: searchParams.get("q") ?? "",
      status: searchParams.get("status") ?? "",
      level: searchParams.get("level") ?? "",
      source: searchParams.get("source") ?? "",
      route_key: searchParams.get("route_key") ?? "",
      from_ms: searchParams.get("from_ms") ?? "",
      to_ms: searchParams.get("to_ms") ?? "",
      cursor: searchParams.get("cursor") ?? "",
    }),
    [searchParams],
  );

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
      detailControllerRef.current?.abort();
    };
  }, [load]);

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
    setPrevious([]);
    setSearchParams({}, { replace: true });
  };

  const inspect = async (item: MessageItem) => {
    detailControllerRef.current?.abort();
    const controller = new AbortController();
    detailControllerRef.current = controller;
    setDetailError("");
    setSelected(item);
    setDetailLoading(true);
    try {
      const detail = await managementAPI.message(item.id, controller.signal);
      if (controller.signal.aborted) return;
      setSelected(detail);
    } catch (reason) {
      if (controller.signal.aborted) return;
      setDetailError(
        reason instanceof Error ? reason.message : "无法加载消息详情",
      );
    } finally {
      if (detailControllerRef.current === controller) {
        detailControllerRef.current = undefined;
        setDetailLoading(false);
      }
    }
  };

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
      setSelected(null);
      await load(true);
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "取消失败");
    }
  };

  return (
    <section className="space-y-6">
      <PageHeader
        eyebrow="运行记录 / 消息"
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
            <thead className="border-b border-border bg-muted/65 text-[11px] font-semibold tracking-wider text-muted-foreground uppercase">
              <tr>
                <th className="px-4 py-2.5 font-medium">级别</th>
                <th className="px-4 py-2.5 font-medium">消息</th>
                <th className="px-4 py-2.5 font-medium">来源</th>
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
                  onClick={() => void inspect(item)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault();
                      void inspect(item);
                    }
                  }}
                  className="cursor-pointer transition-colors hover:bg-gray-50 focus-visible:bg-indigo-50/60 focus-visible:outline-none dark:even:bg-muted/20 dark:hover:bg-blue-500/[0.045] dark:focus-visible:bg-blue-500/[0.06]"
                >
                  <td className="px-4 py-3">
                    <StatusBadge status={item.level} />
                  </td>
                  <td className="max-w-md px-4 py-3 xl:max-w-xl">
                    <p className="truncate font-medium text-foreground">
                      {item.title || "(无标题)"}
                    </p>
                    <p className="mt-0.5 truncate text-xs text-muted-foreground">
                      {truncateText(item.content, 110) || "-"}
                    </p>
                  </td>
                  <td className="px-4 py-3 text-xs text-muted-foreground">
                    {item.source || "-"}
                  </td>
                  <td className="px-4 py-3">
                    <StatusBadge status={item.status} />
                  </td>
                  <td className="px-4 py-3 font-mono text-xs whitespace-nowrap text-muted-foreground tabular-nums">
                    {formatDate(item.created_at)}
                  </td>
                  <td className="px-4 py-3 font-mono text-xs text-muted-foreground">
                    <code>{item.id}</code>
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
        open={Boolean(selected)}
        onOpenChange={(open) => {
          if (!open) {
            detailControllerRef.current?.abort();
            setDetailLoading(false);
            setSelected(null);
          }
        }}
      >
        <DialogContent className="max-w-3xl">
          {selected && (
            <>
              <DialogHeader>
                <p className="font-mono text-[11px] text-muted-foreground uppercase">
                  MESSAGE DETAIL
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
                </dl>

                <div className="space-y-2">
                  <h3 className="text-xs font-semibold text-foreground">
                    关联投递
                  </h3>
                  {detailLoading && !selected.deliveries?.length ? (
                    <Skeleton className="h-12 w-full" />
                  ) : selected.deliveries?.length ? (
                    <div className="divide-y divide-border rounded-lg border border-border">
                      {selected.deliveries.map((d) => (
                        <div
                          key={String(d.id)}
                          className="flex items-center justify-between gap-3 px-3 py-2 text-xs"
                        >
                          <code className="truncate text-muted-foreground">
                            {String(d.id)}
                          </code>
                          <span className="font-medium text-foreground">
                            {String(d.channel_name)}
                          </span>
                          <StatusBadge status={String(d.status)} />
                        </div>
                      ))}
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
          )}
        </DialogContent>
      </Dialog>
    </section>
  );
}
