import { RecordID, ShortID } from "@/components/shared/record-id";
import { MessageTrace } from "./message-trace";
import { MessageDeliveries } from "./message-deliveries";
import { useLiveRecords } from "@/hooks/use-live-records";
import { useRecordQuery } from "@/hooks/use-record-query";
import { RecordFilters, RecordPager } from "@/components/shared/record-filters";
import * as React from "react";
import { Link, useSearchParams } from "react-router";
import { ArrowUpRight, MessageSquareText } from "lucide-react";
import { toast } from "sonner";
import {
  managementAPI,
  type DeliverySummary,
  type MessageItem,
} from "@/api/management";
import { useConfirm } from "@/contexts/confirm";
import { displayStatus, formatDate, truncateText } from "@/lib/format";
import { cn } from "@/lib/utils";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { EmptyState, ErrorAlert } from "@/components/shared/page-header";
import { StatusBadge } from "@/components/shared/status-badge";

const ID_LINK_CLASS =
  "group inline-flex max-w-full items-center gap-1 font-mono text-indigo-600 underline-offset-4 transition-colors hover:text-indigo-700 hover:underline focus-visible:rounded-xs focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring dark:text-blue-400 dark:hover:text-blue-300";

const deliveryStates: (keyof DeliverySummary)[] = [
  "dead",
  "retry",
  "processing",
  "pending",
  "succeeded",
  "cancelled",
  "skipped",
];

function MessageResult({ item }: { item: MessageItem }) {
  const summary = item.delivery_summary;
  const states =
    summary && deliveryStates.filter((state) => summary[state] > 0);
  // 未匹配路由、仅进入摘要桶的消息没有直接投递，保留接入状态。
  if (!summary || !states?.length) return <StatusBadge status={item.status} />;
  return (
    <div
      title={`消息状态 · ${displayStatus(item.status)}`}
      className="flex w-max max-w-[min(100%,13rem)] flex-wrap gap-1"
    >
      {states.map((state) => (
        <StatusBadge
          key={state}
          status={state}
          label={`${displayStatus(state)} ${summary[state]}`}
        />
      ))}
    </div>
  );
}

export function MessagesPage() {
  const [searchParams] = useSearchParams();
  const confirm = useConfirm();

  const [items, setItems] = React.useState<MessageItem[]>([]);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");
  const [nextCursor, setNextCursor] = React.useState("");
  const records = useRecordQuery("messages");
  const { activeFilters } = records;
  const listControllerRef = React.useRef<AbortController | undefined>(
    undefined,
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
          setLoading(false);
        }
      }
    },
    [activeFilters],
  );

  React.useEffect(() => {
    setItems([]);
    setNextCursor("");
    void load(true);
    return () => {
      listControllerRef.current?.abort();
    };
  }, [load]);

  const {
    selected,
    detailId,
    detailError,
    detailLoading,
    openDetail,
    closeDetail,
    refresh,
  } = useLiveRecords("消息", load, managementAPI.message);

  const detailHref = (id: string) => {
    const next = new URLSearchParams(searchParams);
    next.set("detail", id);
    return `/messages?${next.toString()}`;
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
      closeDetail();
      await load(true);
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "取消失败");
      await refresh();
    }
  };

  return (
    <section className="space-y-6">
      <RecordFilters records={records} />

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
        <div className="nr-list nr-messages">
          <table className="w-full text-left text-sm">
            <thead>
              <tr>
                <th data-cell="level" className="px-4 py-2.5 font-medium">
                  级别
                </th>
                <th data-cell="headline" className="px-4 py-2.5 font-medium">
                  消息
                </th>
                <th data-cell="source" className="px-4 py-2.5 font-medium">
                  来源
                </th>
                <th data-cell="secondary" className="px-4 py-2.5 font-medium">
                  Token
                </th>
                <th data-cell="secondary" className="px-4 py-2.5 font-medium">
                  调用者 IP
                </th>
                <th data-cell="state" className="px-4 py-2.5 font-medium">
                  投递结果
                </th>
                <th data-cell="time" className="px-4 py-2.5 font-medium">
                  接入时间
                </th>
                <th data-cell="identity" className="px-4 py-2.5 font-medium">
                  消息 ID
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
                  className={cn(
                    "cursor-pointer transition-colors hover:bg-gray-50 focus-visible:bg-indigo-50/60 focus-visible:outline-none dark:even:bg-muted/20 dark:hover:bg-blue-500/[0.045] dark:focus-visible:bg-blue-500/[0.06]",
                    detailId === item.id &&
                      "bg-indigo-50/60 dark:bg-blue-500/[0.08]",
                  )}
                >
                  <td data-cell="level" className="px-4 py-3">
                    <StatusBadge status={item.level} />
                  </td>
                  <td data-cell="headline" className="min-w-44 px-4 py-3">
                    <p className="line-clamp-2 font-medium text-foreground @min-[43rem]/records:line-clamp-1">
                      {item.title || "(无标题)"}
                    </p>
                    <p className="mt-0.5 truncate text-xs text-muted-foreground">
                      {truncateText(item.content, 110) || "-"}
                    </p>
                  </td>
                  <td
                    data-cell="source"
                    className="truncate px-4 py-3 text-xs text-muted-foreground"
                    title={item.source}
                  >
                    {item.source || "-"}
                  </td>
                  <td
                    data-cell="secondary"
                    className="truncate px-4 py-3 text-xs"
                    title={item.token_name}
                  >
                    {item.token_name || "-"}
                  </td>
                  <td
                    data-cell="secondary"
                    className="truncate px-4 py-3 font-mono text-xs text-muted-foreground"
                    title={item.caller_ip}
                  >
                    {item.caller_ip || "-"}
                  </td>
                  <td data-cell="state" className="px-4 py-3">
                    <MessageResult item={item} />
                  </td>
                  <td
                    data-cell="time"
                    className="px-4 py-3 text-xs whitespace-nowrap text-muted-foreground tabular-nums"
                  >
                    {formatDate(item.created_at)}
                  </td>
                  <td
                    data-cell="identity"
                    className="px-4 py-3 font-mono text-xs"
                  >
                    <Link
                      to={detailHref(item.id)}
                      replace
                      onClick={(e) => e.stopPropagation()}
                      onKeyDown={(e) => e.stopPropagation()}
                      title="查看消息详情"
                      className={ID_LINK_CLASS}
                    >
                      <ShortID value={item.id} />
                      <ArrowUpRight className="size-3 shrink-0 opacity-70 transition-opacity group-hover:opacity-100" />
                    </Link>
                  </td>
                </tr>
              ))}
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
        <DialogContent className="max-w-3xl">
          {selected ? (
            <>
              <DialogHeader>
                <p className="text-caption font-medium text-muted-foreground">
                  消息详情
                </p>
                <DialogTitle>{selected.title || "(无标题)"}</DialogTitle>
                <RecordID value={selected.id} />
              </DialogHeader>

              <div className="@container mt-3 space-y-4">
                <ErrorAlert message={detailError} />
                <div className="max-h-48 overflow-y-auto rounded-lg border border-border bg-muted/30 p-3.5 text-sm leading-relaxed whitespace-pre-wrap text-foreground">
                  {selected.content}
                </div>

                <dl className="grid grid-cols-1 gap-3 rounded-lg border border-border p-1.5 text-caption @min-[15rem]:grid-cols-2 @min-[15rem]:p-3.5 @lg:grid-cols-4">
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
                    <dd className="mt-1 text-foreground">
                      <RecordID label="请求 ID" value={selected.request_id} />
                    </dd>
                  </div>
                  <div className="@min-[15rem]:col-span-2">
                    <dt className="text-muted-foreground">Token</dt>
                    <dd className="mt-1 font-medium wrap-anywhere text-foreground">
                      {selected.token_name || "-"}
                    </dd>
                  </div>
                  <div className="@min-[15rem]:col-span-2">
                    <dt className="text-muted-foreground">调用者 IP</dt>
                    <dd className="mt-1 text-foreground">
                      <RecordID label="调用者 IP" value={selected.caller_ip} />
                    </dd>
                  </div>
                </dl>

                {detailLoading ? (
                  <Skeleton className="h-20 w-full" />
                ) : (
                  <>
                    <MessageDeliveries
                      key={selected.id}
                      message={selected}
                      refresh={refresh}
                      disabled={!!detailError}
                    />
                    <MessageTrace message={selected} />
                  </>
                )}

                {!detailLoading &&
                  !detailError &&
                  ["accepted", "routed", "no_route"].includes(
                    selected.status,
                  ) &&
                  !selected.digest_targets?.length &&
                  !selected.deliveries?.some((d) =>
                    ["processing", "succeeded", "dead"].includes(d.status),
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
                <p className="text-caption font-medium text-muted-foreground">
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
