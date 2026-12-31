import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { ListFilter, Plus, Search, Send } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/select";
import { cn } from "@/lib/utils";
import type { ChannelIndex } from "./use-channel-index";
import type { RouteWorkspace } from "./use-route-set";
import { VirtualList, type ListHandle } from "./virtual-list";

export const componentType = "application/x-notifyrelay-component";

const defaults = { provider: "", status: "", usage: "" };

function Filters({
  platforms,
  count,
  value,
  change,
}: {
  platforms: Map<string, string>;
  count: number;
  value: typeof defaults;
  change: (value: typeof defaults) => void;
}) {
  useLocale();
  const [open, setOpen] = React.useState(false);
  const panel = React.useRef<HTMLDivElement>(null);
  const toggle = React.useRef<HTMLButtonElement>(null);
  const active = Object.values(value).filter(Boolean).length;
  React.useEffect(() => {
    if (!open) return;
    function dismiss(e: PointerEvent) {
      if (!panel.current?.contains(e.target as Node)) setOpen(false);
    }
    document.addEventListener("pointerdown", dismiss);
    return () => document.removeEventListener("pointerdown", dismiss);
  }, [open]);
  return (
    <div
      ref={panel}
      onKeyDown={(e) => {
        if (!open) return;
        // 筛选面板内的按键只作用于筛选，避免误删画布上仍选中的节点。
        e.stopPropagation();
        if (e.key === "Escape" && !e.nativeEvent.isComposing) {
          setOpen(false);
          toggle.current?.focus();
        }
      }}
      onBlur={(e) => {
        if (e.relatedTarget && !e.currentTarget.contains(e.relatedTarget))
          setOpen(false);
      }}
    >
      <Button
        ref={toggle}
        size="icon-sm"
        variant={active || open ? "secondary" : "ghost"}
        className={cn(
          "size-8",
          !!active && "text-indigo-600 dark:text-indigo-300",
        )}
        aria-label={tr("routes.filterChannels")}
        aria-expanded={open}
        title={tr("routes.filterByPlatformStatusAndCanvas")}
        onClick={() => setOpen(!open)}
      >
        <ListFilter />
        {!!active && <span className="text-caption">{active}</span>}
      </Button>
      {open && (
        <div
          role="group"
          aria-label={tr("routes.channelFilters")}
          className="absolute inset-x-2 top-full z-10 space-y-2 rounded-lg border bg-popover p-3 text-popover-foreground shadow-lg"
        >
          <NativeSelect
            aria-label={tr("routes.platform")}
            className="h-8 text-xs"
            value={value.provider}
            onChange={(e) => change({ ...value, provider: e.target.value })}
          >
            <option value="">{tr("routes.allPlatforms")}</option>
            {Array.from(platforms, ([type, label]) => (
              <option key={type} value={type}>
                {label}
              </option>
            ))}
          </NativeSelect>
          <NativeSelect
            aria-label={tr("channels.channelStatus")}
            className="h-8 text-xs"
            value={value.status}
            onChange={(e) => change({ ...value, status: e.target.value })}
          >
            <option value="">{tr("channels.allStatuses")}</option>
            <option value="enabled">{tr("channels.enabled")}</option>
            <option value="disabled">{tr("agents.disabled")}</option>
          </NativeSelect>
          <NativeSelect
            aria-label={tr("routes.canvasUse")}
            className="h-8 text-xs"
            value={value.usage}
            onChange={(e) => change({ ...value, usage: e.target.value })}
          >
            <option value="">{tr("routes.allChannels")}</option>
            <option value="used">{tr("routes.onCanvas")}</option>
            <option value="unused">{tr("routes.notAdded")}</option>
          </NativeSelect>
          <div className="flex justify-between">
            <Button variant="ghost" size="sm" onClick={() => change(defaults)}>
              {tr("routes.resetFilters")}
            </Button>
            <Button size="sm" onClick={() => setOpen(false)}>
              {tr("routes.done")}
              {count})
            </Button>
          </div>
        </div>
      )}
    </div>
  );
}

export function ChannelPicker({
  index,
  add,
  library,
}: {
  index: ChannelIndex;
  add: (id: string) => void;
  library?: Pick<RouteWorkspace, "focus" | "groups"> & {
    locate: (id: string) => void;
  };
}) {
  useLocale();
  const [query, setQuery] = React.useState("");
  const [filters, setFilters] = React.useState(defaults);
  const term = React.useDeferredValue(query.trim().toLowerCase());
  const groups = library?.groups;
  const list = React.useRef<ListHandle>(null);
  const { provider, status, usage } = filters;
  const used = usage ? groups : undefined;
  const items = React.useMemo(
    () =>
      !term && !provider && !status && !usage
        ? index.items
        : index.items.filter(
            (ch) =>
              (!term || ch.text.includes(term)) &&
              (!provider || ch.provider_type === provider) &&
              (!status || ch.enabled === (status === "enabled")) &&
              (!usage || used?.has(ch.id) === (usage === "used")),
          ),
    [index, term, provider, status, usage, used],
  );
  React.useLayoutEffect(() => list.current?.reveal(0), [term, filters]);
  const filtered = !!(query || provider || status || usage);
  function locateNext(ids: string[]) {
    if (!library || !ids.length) return;
    const i = ids.indexOf(library.focus ?? "");
    library.locate(ids[(i + 1) % ids.length]);
  }
  return (
    <>
      <div className="relative flex items-center gap-1 px-2 pb-1">
        <Search className="pointer-events-none absolute left-4 size-3.5 text-muted-foreground" />
        <Input
          type="search"
          aria-label={
            library
              ? tr("routes.searchChannels")
              : tr("routes.findChannelsToAdd")
          }
          autoFocus={!library}
          className="h-8 min-w-0 pl-7 text-xs"
          placeholder={tr("routes.nameShortIdOrPlatform")}
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (
              e.key !== "Enter" ||
              e.nativeEvent.isComposing ||
              !items.length ||
              term !== query.trim().toLowerCase()
            )
              return;
            if (library) locateNext(groups?.get(items[0].id) ?? []);
            else add(items[0].id);
          }}
        />
        {library && (
          <Filters
            platforms={index.platforms}
            count={items.length}
            value={filters}
            change={setFilters}
          />
        )}
      </div>
      {filtered && (
        <div className="flex items-center justify-between px-3 pb-1 text-caption text-muted-foreground">
          <span aria-live="polite" className="tabular-nums">
            {items.length}/
            {tr("agents.channels", { count: index.items.length })}
          </span>
          <button
            className="cursor-pointer hover:text-foreground"
            onClick={() => {
              setQuery("");
              setFilters(defaults);
            }}
          >
            {tr("routes.reset")}
          </button>
        </div>
      )}
      <VirtualList
        ref={list}
        label={
          library ? tr("routes.channelList") : tr("routes.availableChannels")
        }
        items={items}
        rowHeight={48}
        empty={
          filtered ? (
            tr("routes.noMatchingChannels")
          ) : (
            <>
              {tr("routes.createAChannelIn")}{" "}
              <a
                className="underline"
                href="/channels"
                target="_blank"
                rel="noreferrer"
              >
                {tr("common.channels")}
              </a>{" "}
              {tr("routes.first")}
            </>
          )
        }
        render={(ch) => {
          const ids = groups?.get(ch.id) ?? [];
          const detail = [ch.platform, ch.short_id].filter(Boolean).join(" · ");
          return (
            <div
              className={cn(
                "flex h-full items-center rounded-md pr-1 hover:bg-accent",
                ids.includes(library?.focus ?? "") && "bg-accent",
              )}
            >
              <button
                className={cn(
                  "flex h-full min-w-0 flex-1 items-center gap-2 px-2 text-left",
                  library
                    ? "cursor-grab active:cursor-grabbing"
                    : "cursor-pointer",
                )}
                title={
                  ch.name +
                  " · " +
                  detail +
                  (library ? tr("routes.clickOrDragToAddA") : "")
                }
                aria-label={
                  library ? tr("routes.addChannel") + ch.name : ch.name
                }
                draggable={!!library}
                onDragStart={(e) => {
                  e.dataTransfer.effectAllowed = "copy";
                  e.dataTransfer.setData(componentType, ch.id);
                }}
                onClick={() => add(ch.id)}
              >
                <Send
                  className={cn(
                    "size-3.5 shrink-0",
                    ch.enabled
                      ? "text-teal-600 dark:text-teal-400"
                      : "text-muted-foreground",
                  )}
                />
                <span className="min-w-0 flex-1">
                  <span className="flex items-center gap-1">
                    <span className="truncate font-medium">{ch.name}</span>
                    {!ch.enabled && (
                      <span className="shrink-0 text-caption text-amber-700 dark:text-amber-400">
                        {tr("channels.disable2")}
                      </span>
                    )}
                  </span>
                  <span className="flex gap-1 text-caption text-muted-foreground">
                    <span className="truncate">{ch.platform}</span>
                    {ch.short_id && (
                      <span className="max-w-[60%] shrink-0 truncate">
                        · {ch.short_id}
                      </span>
                    )}
                  </span>
                </span>
                <Plus className="size-3.5 shrink-0 text-muted-foreground" />
              </button>
              {!!ids.length && (
                <button
                  title={tr("routes.nodesOnCanvasClickToLocate", {
                    value1: ids.length,
                  })}
                  aria-label={tr("routes.locateChannel") + ch.name}
                  className="min-w-6 cursor-pointer rounded border bg-card px-1 py-0.5 text-caption font-medium text-muted-foreground tabular-nums hover:text-foreground"
                  onClick={() => locateNext(ids)}
                >
                  {ids.length}
                </button>
              )}
            </div>
          );
        }}
      />
    </>
  );
}
