import * as React from "react";
import {
  ChevronDown,
  ChevronUp,
  GripVertical,
  Plus,
  RefreshCw,
  Search,
  Send,
  Split,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import type { Channel } from "@/api/channels";
import { moveRule, type RouteWorkspace } from "./use-route-set";

export const componentType = "application/x-notifyrelay-component";
const sortType = "application/x-notifyrelay-order";

export function Library({
  workspace: w,
  channels,
  add,
  locate,
  onRefresh,
}: {
  workspace: RouteWorkspace;
  channels: Channel[];
  add: (kind: string) => void;
  locate: (id: string) => void;
  onRefresh: () => Promise<void>;
}) {
  function locateNext(ids: string[]) {
    const i = ids.indexOf(w.focus ?? "");
    locate(ids[(i + 1) % ids.length]);
  }
  const [refreshing, setRefreshing] = React.useState(false);
  const [search, setSearch] = React.useState("");
  const term = search.trim().toLowerCase();
  const list = channels.filter(
    (c) =>
      !c.archived_at &&
      [c.name, c.provider_type, c.short_id]
        .join(" ")
        .toLowerCase()
        .includes(term),
  );
  const rules = w.items
    .map((r, i) => ({ r, i }))
    .filter(({ r }) => r.name.toLowerCase().includes(term));
  const drag = (e: React.DragEvent, kind: string) => {
    e.dataTransfer.effectAllowed = "copy";
    e.dataTransfer.setData(componentType, kind);
  };
  return (
    <aside
      aria-label="组件库"
      className="flex h-full w-52 shrink-0 flex-col border-r bg-card text-label @max-[36rem]/board:w-36"
    >
      <div className="space-y-3 p-3">
        <h3 className="flex items-center justify-between font-semibold">
          组件库
          <div className="flex items-center gap-1">
            <span className="text-caption font-normal text-muted-foreground @max-[36rem]/board:hidden">
              点击或拖入
            </span>
            <Button
              size="icon-sm"
              variant="ghost"
              className="size-5"
              aria-label="刷新组件库"
              title="刷新通道和模板"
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
          </div>
        </h3>
        <div className="relative">
          <Search className="absolute top-2 left-2 size-4 text-muted-foreground" />
          <Input
            aria-label="搜索规则或通道"
            className="h-8 pl-7 text-xs"
            placeholder="搜索规则或通道"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            onKeyDown={(e) => {
              if (e.key !== "Enter") return;
              if (rules.length) locate(rules[0].r.id!);
              else if (list.length) {
                const existing = w.groups.get(list[0].id) ?? [];
                if (existing.length) locateNext(existing);
              }
            }}
          />
        </div>
        <Button
          variant="outline"
          size="sm"
          draggable
          onDragStart={(e) => drag(e, "rule")}
          className="h-10 w-full cursor-grab justify-start border-dashed border-indigo-300 text-indigo-700 active:cursor-grabbing dark:border-indigo-500/60 dark:text-indigo-300"
          onClick={() => add("rule")}
        >
          <Split />
          添加规则
          <Plus className="ml-auto" />
        </Button>
      </div>
      <h4 className="px-3 pt-1 pb-2 font-medium text-muted-foreground">
        通知通道 · {list.length}
      </h4>
      <div className="min-h-14 shrink overflow-y-auto px-2 pb-2 max-h-[36%]">
        {list.map((ch) => {
          const ids = w.groups.get(ch.id) ?? [];
          return (
            <div
              key={ch.id}
              className={cn(
                "flex items-center rounded-md pr-1 hover:bg-accent",
                ids.includes(w.focus ?? "") && "bg-accent",
              )}
            >
              <button
                className="flex min-w-0 flex-1 cursor-grab items-center gap-2 p-2 text-left active:cursor-grabbing"
                title={ch.name + " · 点击或拖入新节点"}
                aria-label={"添加通道 " + ch.name}
                draggable
                onDragStart={(e) => drag(e, ch.id)}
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
                  <span className="block truncate font-medium">{ch.name}</span>
                  <span className="block truncate text-caption text-muted-foreground">
                    {ch.provider_type}
                    {!ch.enabled ? " · 停用" : ""}
                  </span>
                </span>
                <Plus className="size-3.5 shrink-0 text-muted-foreground" />
              </button>
              {!!ids.length && (
                <button
                  title={`画布上有 ${ids.length} 个节点，点击依次定位`}
                  aria-label={"定位通道 " + ch.name}
                  className="min-w-6 cursor-pointer rounded border bg-card px-1 py-0.5 text-caption font-medium text-muted-foreground tabular-nums hover:text-foreground"
                  onClick={() => locateNext(ids)}
                >
                  {ids.length}
                </button>
              )}
            </div>
          );
        })}
        {!list.length && (
          <p className="p-2 text-xs text-muted-foreground">
            {term ? (
              "无匹配通道"
            ) : (
              <>
                请先在{" "}
                <a
                  className="underline"
                  href="/channels"
                  target="_blank"
                  rel="noreferrer"
                >
                  通知通道
                </a>{" "}
                中创建通道。
              </>
            )}
          </p>
        )}
      </div>
      <h4 className="flex items-center justify-between border-t px-3 pt-3 pb-2 font-semibold">
        匹配顺序
        <span className="text-caption font-normal text-muted-foreground @max-[36rem]/board:hidden">
          拖动排序
        </span>
      </h4>
      <div className="min-h-14 flex-1 overflow-y-auto px-1.5">
        {rules.map(({ r, i }) => (
          <div
            key={r.id}
            draggable
            onDragStart={(e) => {
              e.dataTransfer.effectAllowed = "move";
              e.dataTransfer.setData(sortType, String(i));
            }}
            onDragOver={(e) => {
              if (e.dataTransfer.types.includes(sortType)) e.preventDefault();
            }}
            onDrop={(e) => {
              if (!e.dataTransfer.types.includes(sortType)) return;
              e.preventDefault();
              w.change(
                moveRule(w.items, Number(e.dataTransfer.getData(sortType)), i),
              );
            }}
            className={cn(
              "group flex cursor-grab items-center gap-1 rounded-md px-1 py-1 hover:bg-accent active:cursor-grabbing",
              w.focus === r.id && "bg-accent",
              !r.enabled && "text-muted-foreground",
            )}
          >
            <GripVertical className="size-3.5 shrink-0 text-muted-foreground" />
            <button
              className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 text-left"
              onClick={() => locate(r.id!)}
              title={r.name}
            >
              <span className="text-caption text-muted-foreground tabular-nums">
                {String(i + 1).padStart(2, "0")}
              </span>
              <span className="truncate">{r.name || "未命名规则"}</span>
            </button>
            <div className="flex opacity-0 group-focus-within:opacity-100 group-hover:opacity-100 @max-[36rem]/board:hidden">
              {[-1, 1].map((step) => (
                <Button
                  key={step}
                  size="icon-sm"
                  variant="ghost"
                  className="w-5"
                  aria-label={(step === 1 ? "下移 " : "上移 ") + r.name}
                  disabled={!w.items[i + step]}
                  onClick={() => w.change(moveRule(w.items, i, i + step))}
                >
                  {step === 1 ? <ChevronDown /> : <ChevronUp />}
                </Button>
              ))}
            </div>
          </div>
        ))}
        {!rules.length && (
          <p className="p-2 text-xs text-muted-foreground">
            {term ? "无匹配规则" : "还没有规则"}
          </p>
        )}
      </div>
    </aside>
  );
}
