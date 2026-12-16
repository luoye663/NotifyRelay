import * as React from "react";
import { useSearchParams } from "react-router";
import { ChevronLeft, ChevronRight, FileClock } from "lucide-react";
import { managementAPI, type AuditItem } from "@/api/management";
import {
  datetimeLocalFromMillis,
  formatDate,
  millisFromDatetimeLocal,
} from "@/lib/format";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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

export function AuditPage() {
  const [searchParams, setSearchParams] = useSearchParams();

  const [items, setItems] = React.useState<AuditItem[]>([]);
  const [selected, setSelected] = React.useState<AuditItem | null>(null);
  const [loading, setLoading] = React.useState(true);
  const [error, setError] = React.useState("");
  const [nextCursor, setNextCursor] = React.useState("");
  const [previous, setPrevious] = React.useState<string[]>([]);

  const [actor, setActor] = React.useState(searchParams.get("actor") ?? "");
  const [action, setAction] = React.useState(searchParams.get("action") ?? "");
  const [resource, setResource] = React.useState(
    searchParams.get("resource") ?? "",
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

  const activeFilters = React.useMemo(
    () => ({
      actor: searchParams.get("actor") ?? "",
      action: searchParams.get("action") ?? "",
      resource: searchParams.get("resource") ?? "",
      from_ms: searchParams.get("from_ms") ?? "",
      to_ms: searchParams.get("to_ms") ?? "",
      cursor: searchParams.get("cursor") ?? "",
    }),
    [searchParams],
  );

  const hasFilters = Boolean(
    actor || action || resource || fromLocal || toLocal,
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
      }
      setLoading(false);
    }
  }, [activeFilters]);

  React.useEffect(() => {
    void load();
    return () => listControllerRef.current?.abort();
  }, [load]);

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
      actor,
      action,
      resource,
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
    setActor("");
    setAction("");
    setResource("");
    setFromLocal("");
    setToLocal("");
    setPrevious([]);
    setSearchParams({}, { replace: true });
  };

  return (
    <section className="space-y-6">
      <PageHeader
        eyebrow="系统 / 审计"
        title="审计日志"
        description="追踪管理员操作、资源变更事件以及对应请求 ID。"
      />

      <form
        onSubmit={(e) => applyFilters(e)}
        className="grid grid-cols-1 gap-3 rounded-lg border border-border bg-card p-3.5 sm:grid-cols-2 lg:grid-cols-6"
      >
        <div className="space-y-1">
          <Label htmlFor="aud-actor">操作者</Label>
          <NativeSelect
            id="aud-actor"
            value={actor}
            onChange={(e) => setActor(e.target.value)}
          >
            <option value="">全部操作者</option>
            <option value="admin">admin</option>
            <option value="api_token">api_token</option>
            <option value="system">system</option>
          </NativeSelect>
        </div>
        <div className="space-y-1">
          <Label htmlFor="aud-action">操作</Label>
          <Input
            id="aud-action"
            maxLength={128}
            className="font-mono text-xs"
            value={action}
            onChange={(e) => setAction(e.target.value)}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor="aud-resource">资源类型</Label>
          <Input
            id="aud-resource"
            maxLength={64}
            className="font-mono text-xs"
            value={resource}
            onChange={(e) => setResource(e.target.value)}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor="aud-from">开始时间</Label>
          <Input
            id="aud-from"
            type="datetime-local"
            value={fromLocal}
            onChange={(e) => setFromLocal(e.target.value)}
          />
        </div>
        <div className="space-y-1">
          <Label htmlFor="aud-to">结束时间</Label>
          <Input
            id="aud-to"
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
        <div className="overflow-x-auto rounded-lg border border-border bg-card dark:shadow-[var(--shadow-card)]">
          <table className="w-full text-left text-sm">
            <thead className="border-b border-border bg-muted/65 text-[11px] font-semibold tracking-wider text-muted-foreground uppercase">
              <tr>
                <th className="px-4 py-2.5 font-medium">时间</th>
                <th className="px-4 py-2.5 font-medium">操作</th>
                <th className="px-4 py-2.5 font-medium">操作者</th>
                <th className="px-4 py-2.5 font-medium">资源</th>
                <th className="px-4 py-2.5 font-medium">请求 ID</th>
                <th className="px-4 py-2.5 font-medium">摘要</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-border">
              {items.map((item) => (
                <tr
                  key={item.id}
                  tabIndex={0}
                  onClick={() => setSelected(item)}
                  onKeyDown={(e) => {
                    if (e.key === "Enter" || e.key === " ") {
                      e.preventDefault();
                      setSelected(item);
                    }
                  }}
                  className="cursor-pointer transition-colors hover:bg-gray-50 focus-visible:bg-indigo-50/60 focus-visible:outline-none dark:even:bg-muted/20 dark:hover:bg-blue-500/[0.045] dark:focus-visible:bg-blue-500/[0.06]"
                >
                  <td className="px-4 py-3 font-mono text-xs whitespace-nowrap text-muted-foreground tabular-nums">
                    {formatDate(item.created_at)}
                  </td>
                  <td className="px-4 py-3 font-mono text-xs font-semibold text-foreground">
                    {item.action}
                  </td>
                  <td className="px-4 py-3 text-xs">
                    <Badge variant="neutral" className="font-mono">
                      {item.actor_type}
                    </Badge>{" "}
                    <span className="font-mono text-muted-foreground">
                      {item.actor_id || "-"}
                    </span>
                  </td>
                  <td className="px-4 py-3 font-mono text-xs text-muted-foreground">
                    {item.resource_type} / {item.resource_id || "-"}
                  </td>
                  <td className="px-4 py-3 font-mono text-xs text-muted-foreground">
                    <code>{item.request_id || "-"}</code>
                  </td>
                  <td className="max-w-[200px] truncate px-4 py-3 font-mono text-[11px] text-muted-foreground">
                    {JSON.stringify(item.summary)}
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
          if (!open) setSelected(null);
        }}
      >
        <DialogContent className="max-w-2xl">
          {selected && (
            <>
              <DialogHeader>
                <p className="font-mono text-[11px] text-muted-foreground uppercase">
                  AUDIT DETAIL
                </p>
                <DialogTitle className="font-mono">
                  {selected.action}
                </DialogTitle>
                <code className="text-xs text-muted-foreground">
                  {selected.id}
                </code>
              </DialogHeader>

              <div className="mt-3 space-y-4">
                <dl className="grid grid-cols-2 gap-3 rounded-lg border border-border p-3.5 text-xs">
                  <div>
                    <dt className="text-muted-foreground">时间</dt>
                    <dd className="mt-1 font-mono text-foreground tabular-nums">
                      {formatDate(selected.created_at)}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">操作者</dt>
                    <dd className="mt-1 font-mono text-foreground">
                      {selected.actor_type} / {selected.actor_id || "-"}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">资源</dt>
                    <dd className="mt-1 font-mono text-foreground">
                      {selected.resource_type} / {selected.resource_id || "-"}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">请求 ID</dt>
                    <dd className="mt-1 font-mono text-foreground">
                      {selected.request_id || "-"}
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
