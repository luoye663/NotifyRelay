import { useLocale, tr } from "@/i18n";
import * as React from "react";
import {
  ChevronDown,
  Maximize2,
  Minimize2,
  Plus,
  RefreshCw,
  Split,
  X,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import type { RouteWorkspace } from "./use-route-set";
import { ChannelPicker, componentType } from "./channel-picker";
import type { ChannelIndex } from "./use-channel-index";
import type { ListHandle } from "./virtual-list";
import { RuleOrder } from "./rule-order";

const storageKey = "notifyrelay.routes.library";
const defaults = { width: 256, split: 50 };
const clamp = (n: number, min: number, max: number) =>
  Math.min(max, Math.max(min, Math.round(n)));

function readSize() {
  try {
    const size = JSON.parse(localStorage.getItem(storageKey) ?? "null");
    return {
      width: Number.isFinite(size?.width)
        ? clamp(size.width, 224, 360)
        : defaults.width,
      split: Number.isFinite(size?.split)
        ? clamp(size.split, 20, 80)
        : defaults.split,
    };
  } catch {
    return defaults;
  }
}

function Divider({
  vertical,
  value,
  min,
  max,
  change,
}: {
  vertical?: boolean;
  value: number;
  min: number;
  max: number;
  change: (next: number) => void;
}) {
  useLocale();
  const label = vertical
    ? tr("routes.resizeLibrary")
    : tr("routes.resizeSection");
  const reset = vertical ? defaults.width : defaults.split;
  return (
    <div
      role="separator"
      aria-label={label}
      aria-orientation={vertical ? "vertical" : "horizontal"}
      aria-valuemin={min}
      aria-valuemax={max}
      aria-valuenow={value}
      title={label + tr("routes.doubleClickToReset")}
      tabIndex={0}
      className={cn(
        "group z-10 flex touch-none items-center justify-center select-none focus-visible:outline-ring",
        vertical
          ? "absolute inset-y-0 -right-1 w-2 cursor-col-resize @max-[46rem]/board:hidden"
          : "h-2 cursor-row-resize",
      )}
      onDoubleClick={() => change(reset)}
      onKeyDown={(e) => {
        const keys = vertical
          ? ["ArrowLeft", "ArrowRight"]
          : ["ArrowUp", "ArrowDown"];
        if (!keys.includes(e.key)) return;
        e.preventDefault();
        change(
          clamp(
            value + (e.key === keys[0] ? -1 : 1) * (vertical ? 8 : 5),
            min,
            max,
          ),
        );
      }}
      onPointerDown={(e) => {
        if (e.button === 0) e.currentTarget.setPointerCapture(e.pointerId);
      }}
      onPointerMove={(e) => {
        const el = e.currentTarget;
        if (!el.hasPointerCapture(e.pointerId)) return;
        const box = el.parentElement!.getBoundingClientRect();
        const next = vertical
          ? e.clientX - box.left
          : (100 * (e.clientY - box.top - 4)) / (box.height - 8);
        change(clamp(next, min, max));
      }}
    >
      <span
        className={cn(
          "bg-border group-hover:bg-indigo-400 group-active:bg-indigo-500",
          vertical ? "h-full w-px" : "h-px w-full",
        )}
      />
      {!vertical && (
        <span className="absolute h-1 w-7 rounded-full bg-muted-foreground/30 group-hover:bg-indigo-400" />
      )}
    </div>
  );
}

type Section = "channels" | "order";

export function Library({
  orderList,
  workspace: w,
  index,
  add,
  locate,
  onRefresh,
  open,
  close,
}: {
  orderList: React.RefObject<ListHandle | null>;
  workspace: RouteWorkspace;
  index: ChannelIndex;
  add: (kind: string) => void;
  locate: (id: string) => void;
  onRefresh: () => Promise<void>;
  open: boolean;
  close: () => void;
}) {
  useLocale();
  const [refreshing, setRefreshing] = React.useState(false);
  const [size, setSize] = React.useState(readSize);
  const [collapsed, setCollapsed] = React.useState<Section>();
  const [solo, setSolo] = React.useState<Section>();
  const sidebar = React.useRef<HTMLElement>(null);
  React.useEffect(() => {
    const timer = setTimeout(() => {
      try {
        localStorage.setItem(storageKey, JSON.stringify(size));
      } catch {
        // 禁用本地存储时仅保留本次设置。
      }
    }, 150);
    return () => clearTimeout(timer);
  }, [size]);

  function pick(action: (id: string) => void) {
    return (id: string) => {
      if (
        sidebar.current &&
        getComputedStyle(sidebar.current).position === "absolute"
      )
        close();
      action(id);
    };
  }

  function section(name: Section, count: number, content: React.ReactNode) {
    const title =
      name === "channels" ? tr("common.channels") : tr("routes.matchOrder");
    const expanded = solo === name || collapsed !== name;
    const label =
      solo === name
        ? tr("routes.restoreSection")
        : tr("routes.expandOnlyThisSection", { name: title });
    return (
      <section
        hidden={!!solo && solo !== name}
        className="flex min-h-0 flex-col"
      >
        <div className="flex h-9 shrink-0 items-center px-2">
          <button
            aria-expanded={expanded}
            aria-label={title}
            className="flex h-full min-w-0 flex-1 cursor-pointer items-center gap-1.5 font-semibold"
            onClick={() => {
              setSolo(undefined);
              setCollapsed(expanded ? name : undefined);
            }}
          >
            <ChevronDown
              className={cn(
                "size-3.5 text-muted-foreground",
                !expanded && "-rotate-90",
              )}
            />
            {title}
            <span className="text-caption font-normal text-muted-foreground tabular-nums">
              {count}
            </span>
          </button>
          <Button
            size="icon-sm"
            variant="ghost"
            aria-label={label}
            title={label}
            onClick={() => setSolo(solo ? undefined : name)}
          >
            {solo ? <Minimize2 /> : <Maximize2 />}
          </Button>
        </div>
        <div hidden={!expanded} className="flex min-h-0 flex-1 flex-col">
          {content}
        </div>
      </section>
    );
  }
  const rows = solo
    ? "1fr"
    : collapsed === "channels"
      ? "36px 1px 1fr"
      : collapsed === "order"
        ? "1fr 1px 36px"
        : `minmax(148px,${size.split}fr) 8px minmax(148px,${100 - size.split}fr)`;

  return (
    <aside
      ref={sidebar}
      aria-label={tr("routes.library")}
      hidden={!open}
      className="relative flex h-full max-w-[max(224px,calc(100%-300px))] shrink-0 flex-col border-r bg-card text-label @max-[46rem]/board:absolute @max-[46rem]/board:inset-y-0 @max-[46rem]/board:left-0 @max-[46rem]/board:z-30 @max-[46rem]/board:max-w-full @max-[46rem]/board:shadow-xl"
      style={{ width: size.width }}
    >
      <div className="space-y-2 px-3 pt-2 pb-1">
        <div className="flex items-center gap-1">
          <h3 className="mr-auto font-semibold">{tr("routes.library")}</h3>
          <span className="text-caption text-muted-foreground">
            {tr("routes.clickOrDragToAdd")}
          </span>
          <Button
            size="icon-sm"
            variant="ghost"
            aria-label={tr("routes.refreshLibrary")}
            title={tr("routes.refreshChannelsAndTemplates")}
            disabled={refreshing}
            onClick={async () => {
              setRefreshing(true);
              try {
                await onRefresh();
              } finally {
                setRefreshing(false);
              }
            }}
          >
            <RefreshCw className={cn(refreshing && "animate-spin")} />
          </Button>
          <Button
            size="icon-sm"
            variant="ghost"
            className="@min-[46rem]/board:hidden"
            aria-label={tr("routes.closeLibrary")}
            onClick={close}
          >
            <X />
          </Button>
        </div>
        <Button
          variant="outline"
          size="sm"
          draggable
          onDragStart={(e) => {
            e.dataTransfer.effectAllowed = "copy";
            e.dataTransfer.setData(componentType, "rule");
          }}
          className="h-9 w-full cursor-grab justify-start border-dashed border-indigo-300 text-indigo-700 active:cursor-grabbing dark:border-indigo-500/60 dark:text-indigo-300"
          onClick={() => pick(add)("rule")}
        >
          <Split />
          {tr("routes.addRule")}
          <Plus className="ml-auto" />
        </Button>
      </div>
      <div
        className="grid min-h-0 flex-1 grid-cols-[minmax(0,1fr)]"
        style={{ gridTemplateRows: rows }}
      >
        {section(
          "channels",
          index.items.length,
          <ChannelPicker
            index={index}
            add={pick(add)}
            library={{ groups: w.groups, focus: w.focus, locate: pick(locate) }}
          />,
        )}
        {!solo &&
          (collapsed ? (
            <div className="border-t" />
          ) : (
            <Divider
              value={size.split}
              min={20}
              max={80}
              change={(split) => setSize({ ...size, split })}
            />
          ))}
        {section(
          "order",
          w.items.length,
          <RuleOrder list={orderList} workspace={w} locate={pick(locate)} />,
        )}
      </div>
      <Divider
        vertical
        value={size.width}
        min={224}
        max={360}
        change={(width) => setSize({ ...size, width })}
      />
    </aside>
  );
}
