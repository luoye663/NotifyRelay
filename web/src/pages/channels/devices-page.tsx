import { useLocale, tr, language } from "@/i18n";
import { GroupPicker } from "@/pages/agents/group-picker";
import * as React from "react";
import { Link } from "react-router";
import {
  Plus,
  RefreshCw,
  Search,
  Settings,
  MonitorSmartphone,
  ChevronRight,
  Radio,
} from "lucide-react";
import {
  deviceAPI,
  channelAPI,
  type DeviceList,
  type DeviceRow,
} from "@/api/channels";
import { PageHeader, ErrorAlert } from "@/components/shared/page-header";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
  DialogDescription,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { useEventInvalidation } from "@/hooks/use-event-invalidation";
import { DeviceDialog } from "./device-dialog";
import { cn } from "@/lib/utils";

const filters = ["all", "online", "offline", "unpaired", "backlog"] as const;
type Filter = (typeof filters)[number];
function state(row: DeviceRow) {
  return !row.paired ? "unpaired" : row.online ? "online" : "offline";
}
function date(value: number) {
  return value
    ? new Date(value).toLocaleString(language(), {
        month: "2-digit",
        day: "2-digit",
        hour: "2-digit",
        minute: "2-digit",
      })
    : tr("channels.none");
}

export function DevicesPage() {
  useLocale();
  const filterLabels = {
    all: tr("channels.allDevices"),
    online: tr("agents.online"),
    offline: tr("agents.offline"),
    unpaired: tr("channels.awaitingPairing"),
    backlog: tr("channels.withBacklog"),
  };
  const [data, setData] = React.useState<DeviceList>();
  const [error, setError] = React.useState("");
  const [query, setQuery] = React.useState("");
  const [filter, setFilter] = React.useState<Filter>("all");
  const [limit, setLimit] = React.useState(50);
  const [selected, setSelected] = React.useState<{
    id: string;
    name: string;
  }>();
  const [creating, setCreating] = React.useState(false);
  const [name, setName] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  const [createError, setCreateError] = React.useState("");
  const controller = React.useRef<AbortController | undefined>(undefined);

  const load = React.useCallback(async () => {
    controller.current?.abort();
    const current = new AbortController();
    controller.current = current;
    try {
      const list = await deviceAPI.list(current.signal);
      if (!current.signal.aborted) {
        setData(list);
        setError("");
      }
    } catch (reason) {
      if (!current.signal.aborted)
        setError(
          reason instanceof Error
            ? reason.message
            : tr("channels.cannotLoadDeviceStatus"),
        );
    }
  }, []);
  const connected = useEventInvalidation(load, {
    events: ["device.updated", "delivery.updated", "channel.test.updated"],
    debounceMS: 1200,
    refreshOnInitialOpen: false,
  });
  React.useEffect(() => {
    void load();
    return () => controller.current?.abort();
  }, [load]);
  React.useEffect(() => {
    // SSE 为尽力通知。低频校准快照，覆盖跨窗口的配对取消和监听配置变更。
    const refresh = () => {
      if (!document.hidden) void load();
    };
    const poll = setInterval(refresh, connected ? 60000 : 15000);
    document.addEventListener("visibilitychange", refresh);
    return () => {
      clearInterval(poll);
      document.removeEventListener("visibilitychange", refresh);
    };
  }, [connected, load]);

  const [groups, setGroups] = React.useState(["default"]);
  async function create(e: React.FormEvent) {
    e.preventDefault();
    if (!name.trim() || busy) return;
    setBusy(true);
    setCreateError("");
    try {
      const ch = await channelAPI.create({
        name: name.trim(),
        provider_type: "notifyrelay",
        ...(groups.length === 1 && groups[0] === "default"
          ? {}
          : { agent_groups: groups }),
        config: {},
      });
      setName("");
      setGroups(["default"]);
      setCreating(false);
      setSelected(ch);
      void load();
    } catch (reason) {
      setCreateError(
        reason instanceof Error
          ? reason.message
          : tr("channels.cannotAddClient"),
      );
    } finally {
      setBusy(false);
    }
  }
  const rows = data?.items ?? [];
  const online = rows.filter((r) => r.online).length;
  const paired = rows.filter((r) => r.paired).length;
  const pending = rows.reduce((n, r) => n + r.pending, 0);
  const keyword = query.trim().toLowerCase();
  const visible = rows.filter(
    (r) =>
      (filter === "all" ||
        filter === state(r) ||
        (filter === "backlog" && r.pending > 0)) &&
      [r.channel_name, r.name, r.os, r.version].some((text) =>
        text.toLowerCase().includes(keyword),
      ),
  );
  const lines = [
    data?.tcp_listening ? "TCP" : "",
    data?.ws_listening ? "WSS" : "",
  ]
    .filter(Boolean)
    .join(" + ");
  return (
    <div className="space-y-5">
      <PageHeader
        title={tr("common.devices")}
        description={tr("channels.managePhoneAndBrowserPairingsMessage")}
        actions={
          <>
            <Button variant="outline" onClick={() => void load()}>
              <RefreshCw />
              {tr("agents.refresh")}
            </Button>
            <Button
              onClick={() => {
                setCreateError("");
                setCreating(true);
              }}
            >
              <Plus />
              {tr("channels.addClient")}
            </Button>
          </>
        }
      />
      <ErrorAlert message={error} />
      {!data && !error && (
        <p className="text-sm text-muted-foreground">
          {tr("channels.loadingDeviceStatus")}
        </p>
      )}
      {data && (
        <>
          <div
            className={cn(
              "flex flex-wrap items-center justify-between gap-3 rounded-xl border px-4 py-3 text-sm",
              lines ? "bg-card" : "border-amber-500/30 bg-amber-500/5",
            )}
          >
            <div className="flex items-center gap-2">
              <Radio
                className={cn(
                  "size-4",
                  lines ? "text-emerald-600" : "text-amber-600",
                )}
              />
              {lines
                ? tr("channels.listeningOn", { value1: lines })
                : tr("channels.noPushAgentsAvailableCheckAgent")}
            </div>
            <Link
              to="/settings#push-settings"
              className="flex items-center gap-1 text-xs font-medium text-primary hover:underline"
            >
              <Settings className="size-3.5" />
              {tr("channels.pushSettings")}
            </Link>
          </div>
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            {(
              [
                ["paired", tr("channels.paired"), paired],
                ["online", filterLabels.online, online],
                ["offline", filterLabels.offline, paired - online],
                ["pending", tr("channels.pendingMessages"), pending],
              ] as const
            ).map(([key, label, n]) => (
              <div className="rounded-xl border bg-card px-4 py-3" key={key}>
                <div className="text-xs text-muted-foreground">{label}</div>
                <div
                  className={cn(
                    "mt-1 text-2xl font-semibold tabular-nums",
                    key === "online" && "text-emerald-600",
                    key === "pending" && n > 0 && "text-amber-600",
                  )}
                >
                  {n}
                </div>
              </div>
            ))}
          </div>
          <section className="overflow-hidden rounded-xl border bg-card">
            <div className="flex flex-col gap-3 border-b p-3 lg:flex-row lg:items-center lg:justify-between">
              <div className="flex flex-wrap gap-1">
                {filters.map((f) => (
                  <Button
                    key={filterLabels[f]}
                    size="sm"
                    variant={filter === f ? "secondary" : "ghost"}
                    aria-pressed={filter === f}
                    onClick={() => {
                      setFilter(f);
                      setLimit(50);
                    }}
                  >
                    {filterLabels[f]}
                  </Button>
                ))}
              </div>
              <div className="relative lg:w-60">
                <Search className="absolute top-2.5 left-3 size-4 text-muted-foreground" />
                <Input
                  value={query}
                  onChange={(e) => {
                    setQuery(e.target.value);
                    setLimit(50);
                  }}
                  placeholder={tr("channels.searchChannelsModelsOrVersions")}
                  aria-label={tr("channels.searchClients")}
                  className="pl-9"
                />
              </div>
            </div>
            {visible.length === 0 ? (
              <div className="py-14 text-center text-sm text-muted-foreground">
                <MonitorSmartphone className="mx-auto mb-3 size-7" />
                {rows.length === 0
                  ? tr("channels.afterAddingAClientPairIt")
                  : tr("channels.noMatchingDevices")}
              </div>
            ) : (
              <div>
                <div className="divide-y md:hidden">
                  {visible.slice(0, limit).map((row) => (
                    <button
                      type="button"
                      key={row.channel_id}
                      className="flex w-full items-center gap-3 px-4 py-3 text-left"
                      onClick={() =>
                        setSelected({
                          id: row.channel_id,
                          name: row.channel_name,
                        })
                      }
                    >
                      <div className="min-w-0 flex-1 space-y-1">
                        <div className="flex items-center justify-between gap-2">
                          <span className="truncate text-sm font-medium">
                            {row.channel_name}
                          </span>
                          <span
                            className={cn(
                              "shrink-0 text-xs",
                              row.online
                                ? "text-emerald-600"
                                : "text-muted-foreground",
                            )}
                          >
                            {filterLabels[state(row)]} ·{" "}
                            {row.channel_enabled
                              ? tr("channels.enabled")
                              : tr("agents.disabled")}
                          </span>
                        </div>
                        <div className="truncate text-xs text-muted-foreground">
                          {[
                            row.name,
                            row.os,
                            (
                              row.transport || row.last_transport
                            )?.toUpperCase(),
                          ]
                            .filter(Boolean)
                            .join(" · ") || tr("channels.clickToPair")}
                        </div>
                        {row.paired && (
                          <div className="flex justify-between text-xs text-muted-foreground">
                            <span>
                              {tr("channels.lastActivity")}{" "}
                              {date(row.last_activity)}
                            </span>
                            <span>
                              {tr("channels.pending2")} {row.pending}
                            </span>
                          </div>
                        )}
                      </div>
                      <ChevronRight className="size-4 text-muted-foreground" />
                    </button>
                  ))}
                </div>
                <div className="hidden overflow-x-auto md:block">
                  <table className="w-full min-w-[710px] text-left text-sm">
                    <thead className="bg-muted/40 text-xs text-muted-foreground">
                      <tr>
                        {[
                          tr("channels.channelDevice"),
                          tr("channels.connection"),
                          tr("channels.channel2"),
                          tr("channels.lastTransport"),
                          tr("channels.pending2"),
                          tr("channels.lastActivity"),
                          tr("common.action"),
                        ].map((label) => (
                          <th key={label} className="px-4 py-3 font-medium">
                            {label}
                          </th>
                        ))}
                      </tr>
                    </thead>
                    <tbody className="divide-y">
                      {visible.slice(0, limit).map((row) => (
                        <tr key={row.channel_id} className="hover:bg-muted/25">
                          <td className="max-w-52 px-4 py-3">
                            <p
                              className="truncate font-medium"
                              title={row.channel_name}
                            >
                              {row.channel_name}
                            </p>
                            <p className="truncate text-xs text-muted-foreground">
                              {[row.name, row.os, row.version]
                                .filter(Boolean)
                                .join(" · ") || tr("channels.noPairedDevice")}
                            </p>
                          </td>
                          <td className="px-4 py-3">
                            <span
                              className={cn(
                                "inline-flex items-center gap-1.5 text-xs",
                                row.online
                                  ? "text-emerald-600"
                                  : "text-muted-foreground",
                              )}
                            >
                              <span className="size-1.5 rounded-full bg-current" />
                              {filterLabels[state(row)]}
                            </span>
                          </td>
                          <td className="px-4 py-3 text-xs">
                            {row.channel_enabled
                              ? tr("channels.enabled")
                              : tr("agents.disabled")}
                          </td>
                          <td className="px-4 py-3 text-xs">
                            {(
                              row.transport || row.last_transport
                            )?.toUpperCase() || "—"}
                          </td>
                          <td className="px-4 py-3 tabular-nums">
                            {row.pending}
                          </td>
                          <td className="px-4 py-3 text-xs text-muted-foreground">
                            {date(row.last_activity)}
                          </td>
                          <td className="px-4 py-3">
                            <button
                              type="button"
                              className="flex cursor-pointer items-center text-xs font-medium whitespace-nowrap text-primary hover:underline"
                              onClick={() =>
                                setSelected({
                                  id: row.channel_id,
                                  name: row.channel_name,
                                })
                              }
                            >
                              {row.paired
                                ? tr("channels.manageDevice")
                                : tr("channels.pairDevice")}
                              <ChevronRight className="size-4" />
                            </button>
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            )}
            {visible.length > limit && (
              <Button
                variant="ghost"
                className="w-full"
                onClick={() => setLimit(limit + 50)}
              >
                {tr("channels.loadMore")}
              </Button>
            )}
          </section>
        </>
      )}
      {selected && (
        <DeviceDialog
          channel={selected}
          onClose={() => {
            setSelected(undefined);
            void load();
          }}
        />
      )}
      <Dialog
        open={creating}
        onOpenChange={(open) => {
          if (!busy) setCreating(open);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>{tr("channels.addClient")}</DialogTitle>
            <DialogDescription>
              {tr("channels.createASeparateChannelForEach")}
            </DialogDescription>
          </DialogHeader>
          <form className="space-y-4" onSubmit={create}>
            <ErrorAlert message={createError} />
            <div className="space-y-2">
              <Label htmlFor="device-name">{tr("channels.channelName2")}</Label>
              <Input
                id="device-name"
                required
                maxLength={128}
                placeholder={tr("channels.eGOnCallPhone")}
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </div>
            <GroupPicker multiple value={groups} change={setGroups} />
            <Button className="w-full" disabled={!name.trim() || busy}>
              {tr("channels.createAndPair")}
            </Button>
          </form>
        </DialogContent>
      </Dialog>
    </div>
  );
}
