import { useLocale, tr } from "@/i18n";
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
import {
  EmptyState,
  ListFeedback,
  PageHeader,
} from "@/components/shared/page-header";

export function AuditPage() {
  useLocale();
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
      setError(
        reason instanceof Error
          ? reason.message
          : tr("audit.cannotLoadAuditLog"),
      );
    } finally {
      if (listControllerRef.current === controller) {
        listControllerRef.current = undefined;
        setLoading(false);
      }
    }
  }, [activeFilters]);

  React.useEffect(() => {
    setItems([]);
    setError("");
    setNextCursor("");
    void load();
    return () => listControllerRef.current?.abort();
  }, [load]);

  return (
    <section className="space-y-6">
      <PageHeader
        title={tr("common.audit")}
        description={tr("audit.trackAdministratorActionsResourceChangesAnd")}
      />

      <RecordFilters records={records} />

      <ListFeedback
        loading={loading}
        error={error}
        empty={items.length === 0}
        onRetry={load}
      >
        <EmptyState
          icon={<FileClock className="size-4" />}
          title={tr("audit.noAuditEvents")}
          description={tr("audit.noAuditRecordsMatchTheCurrent")}
        />
      </ListFeedback>
      {items.length > 0 && (
        <div className="nr-list">
          <table className="w-full text-left text-sm">
            <thead>
              <tr>
                <th data-cell="time" className="px-4 py-2.5 font-medium">
                  {tr("audit.time")}
                </th>
                <th data-cell="headline" className="px-4 py-2.5 font-medium">
                  {tr("common.action")}
                </th>
                <th data-cell="actor" className="px-4 py-2.5 font-medium">
                  {tr("common.actor")}
                </th>
                <th data-cell="resource" className="px-4 py-2.5 font-medium">
                  {tr("audit.resource")}
                </th>
                <th data-cell="secondary" className="px-4 py-2.5 font-medium">
                  {tr("audit.requestId")}
                </th>
                <th data-cell="secondary" className="px-4 py-2.5 font-medium">
                  {tr("audit.summary")}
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
                    className="px-4 py-3 text-xs whitespace-nowrap text-muted-foreground tabular-nums"
                  >
                    {formatDate(item.created_at)}
                  </td>
                  <td
                    data-cell="headline"
                    className="px-4 py-3 font-mono text-xs font-semibold text-foreground"
                  >
                    {item.action}
                  </td>
                  <td
                    data-cell="actor"
                    data-label={tr("common.actor")}
                    className="px-4 py-3 text-xs"
                  >
                    <Badge variant="neutral" className="font-mono">
                      {item.actor_type}
                    </Badge>{" "}
                    <span className="font-mono text-muted-foreground">
                      <RecordID compact value={item.actor_id ?? ""} />
                    </span>
                  </td>
                  <td
                    data-cell="resource"
                    data-label={tr("audit.resource")}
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
                    className="max-w-[200px] truncate px-4 py-3 font-mono text-caption text-muted-foreground"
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
                <p className="text-caption font-medium text-muted-foreground">
                  {tr("audit.auditDetails")}
                </p>
                <DialogTitle className="font-mono">
                  {selected.action}
                </DialogTitle>
                <RecordID value={selected.id} />
              </DialogHeader>

              <div className="mt-3 space-y-4">
                <dl className="grid grid-cols-1 sm:grid-cols-2 gap-3 rounded-lg border border-border p-3.5 text-xs">
                  <div>
                    <dt className="text-muted-foreground">
                      {tr("audit.time")}
                    </dt>
                    <dd className="mt-1 text-foreground tabular-nums">
                      {formatDate(selected.created_at)}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">
                      {tr("common.actor")}
                    </dt>
                    <dd className="mt-1 font-mono text-foreground">
                      {selected.actor_type} /{" "}
                      <RecordID value={selected.actor_id ?? ""} />
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">
                      {tr("audit.resource")}
                    </dt>
                    <dd className="mt-1 font-mono text-foreground">
                      {selected.resource_type} /{" "}
                      <RecordID value={selected.resource_id ?? ""} />
                    </dd>
                  </div>
                  <div>
                    <dt className="text-muted-foreground">
                      {tr("audit.requestId")}
                    </dt>
                    <dd className="mt-1 font-mono text-foreground">
                      <RecordID value={selected.request_id ?? ""} />
                    </dd>
                  </div>
                </dl>

                <div className="space-y-1.5">
                  <h3 className="text-xs font-semibold text-foreground">
                    {tr("audit.changeSummary")}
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
