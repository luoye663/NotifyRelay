import { RecordID } from "@/components/shared/record-id";
import { useRecordQuery } from "@/hooks/use-record-query";
import { RecordFilters, RecordPager } from "@/components/shared/record-filters";
import * as React from "react";
import { FileClock } from "lucide-react";
import { managementAPI, type AuditItem } from "@/api/management";
import { formatDate } from "@/lib/format";
import { Badge } from "@/components/ui/badge";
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

export function AuditPage() {
  const [items, setItems] = React.useState<AuditItem[]>([]);
  const [selected, setSelected] = React.useState<AuditItem | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");
  const [nextCursor, setNextCursor] = React.useState("");
  const records = useRecordQuery("audit");
  const { activeFilters } = records;
  const listControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );

  const load = React.useCallback(async () => {
    listControllerRef.current?.abort();
    const controller = new AbortController();
    listControllerRef.current = controller;
    setLoading(true);
    try {
      const page = await managementAPI.audit(activeFilters, controller.signal);
      if (controller.signal.aborted) return;
      setItems(page.items);
      setNextCursor(page.next_cursor ?? "");
      setError("");
    } catch (reason) {
      if (controller.signal.aborted) return;
      setError(reason instanceof Error ? reason.message : "无法加载审计日志");
    } finally {
      if (listControllerRef.current === controller) {
        listControllerRef.current = undefined;
        setLoading(false);
      }
    }
  }, [activeFilters]);

  React.useEffect(() => {
    setItems([]);
    setNextCursor("");
    void load();
    return () => listControllerRef.current?.abort();
  }, [load]);

  return (
    <section className="space-y-6">
      <PageHeader
        title="审计日志"
        description="追踪管理员操作、资源变更事件以及对应请求 ID。"
      />

      <RecordFilters records={records} />

      <ErrorAlert message={error} />

      {loading && items.length === 0 ? (
        <div className="space-y-2">
          {Array.from({ length: 5 }).map((_, i) => (
            <Skeleton key={i} className="h-14 w-full rounded-lg" />
          ))}
        </div>
      ) : items.length === 0 ? (
        <EmptyState
          icon={<FileClock className="size-4" />}
          title="暂无审计记录"
          description="当前筛选条件下没有找到审计日志。"
        />
      ) : (
        <div className="nr-list">
          <table className="w-full text-left text-sm">
            <thead className="border-b border-border bg-muted/65 text-[11px] font-semibold tracking-wider text-muted-foreground uppercase">
              <tr>
                <th data-cell="time" className="px-4 py-2.5 font-medium">
                  时间
                </th>
                <th data-cell="headline" className="px-4 py-2.5 font-medium">
                  操作
                </th>
                <th data-cell="actor" className="px-4 py-2.5 font-medium">
                  操作者
                </th>
                <th data-cell="resource" className="px-4 py-2.5 font-medium">
                  资源
                </th>
                <th data-cell="secondary" className="px-4 py-2.5 font-medium">
                  请求 ID
                </th>
                <th data-cell="secondary" className="px-4 py-2.5 font-medium">
                  摘要
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {items.map((item) => (
                <tr
                  key={item.id}
                  tabIndex={0}
                  onClick={() => setSelected(item)}
                  onKeyDown={(e) => {
                    if (
                      e.currentTarget === e.target &&
                      (e.key === "Enter" || e.key === " ")
                    ) {
                      e.preventDefault();
                      setSelected(item);
                    }
                  }}
                  className="cursor-pointer transition-colors hover:bg-gray-50 focus-visible:bg-indigo-50/60 focus-visible:outline-none dark:even:bg-muted/20 dark:hover:bg-blue-500/[0.045] dark:focus-visible:bg-blue-500/[0.06]"
                >
                  <td
                    data-cell="time"
                    className="px-4 py-3 font-mono text-xs whitespace-nowrap text-muted-foreground tabular-nums"
                  >
                    {formatDate(item.created_at)}
                  </td>
                  <td
                    data-cell="headline"
                    className="px-4 py-3 font-mono text-xs font-semibold text-foreground"
                  >
                    {item.action}
                  </td>
                  <td data-cell="actor" className="px-4 py-3 text-xs">
                    <Badge variant="neutral" className="font-mono">
                      {item.actor_type}
                    </Badge>{" "}
                    <span className="font-mono text-muted-foreground">
                      <RecordID compact value={item.actor_id ?? ""} />
                    </span>
                  </td>
                  <td
                    data-cell="resource"
                    className="px-4 py-3 font-mono text-xs text-muted-foreground"
                  >
                    {item.resource_type} /{" "}
                    <RecordID compact value={item.resource_id ?? ""} />
                  </td>
                  <td
                    data-cell="secondary"
                    className="px-4 py-3 font-mono text-xs text-muted-foreground"
                  >
                    <code>
                      <RecordID compact value={item.request_id ?? ""} />
                    </code>
                  </td>
                  <td
                    data-cell="secondary"
                    className="max-w-[200px] truncate px-4 py-3 font-mono text-[11px] text-muted-foreground"
                  >
                    {JSON.stringify(item.summary)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      <RecordPager records={records} next={nextCursor} loading={loading} />

      <Dialog
        open={Boolean(selected)}
        onOpenChange={(open) => {
          if (!open) setSelected(null);
        }}
      >
        <DialogContent className="max-w-2xl">
          {selected && (
            <>
              <DialogHeader>
                <p className="text-[11px] font-medium text-muted-foreground">
                  审计详情
                </p>
                <DialogTitle className="font-mono">
                  {selected.action}
                </DialogTitle>
                <RecordID value={selected.id} />
              </DialogHeader>

              <div className="mt-3 space-y-4">
                <dl className="grid grid-cols-1 sm:grid-cols-2 gap-3 rounded-lg border border-border p-3.5 text-xs">
                  <div>
                    <dt className="text-muted-foreground">时间</dt>
                    <dd className="mt-1 font-mono text-foreground tabular-nums">
                      {formatDate(selected.created_at)}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">操作者</dt>
                    <dd className="mt-1 font-mono text-foreground">
                      {selected.actor_type} /{" "}
                      <RecordID value={selected.actor_id ?? ""} />
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">资源</dt>
                    <dd className="mt-1 font-mono text-foreground">
                      {selected.resource_type} /{" "}
                      <RecordID value={selected.resource_id ?? ""} />
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">请求 ID</dt>
                    <dd className="mt-1 font-mono text-foreground">
                      <RecordID value={selected.request_id ?? ""} />
                    </dd>
                  </div>
                </dl>

                <div className="space-y-1.5">
                  <h3 className="text-xs font-semibold text-foreground">
                    变更摘要
                  </h3>
                  <pre className="max-h-72 overflow-auto rounded-lg border border-border bg-zinc-950 p-3 font-mono text-xs leading-relaxed text-zinc-100">
                    {JSON.stringify(selected.summary, null, 2)}
                  </pre>
                </div>
              </div>
            </>
          )}
        </DialogContent>
      </Dialog>
    </section>
  );
}
