import { useLocale, tr } from "@/i18n";
import * as React from "react";
import {
  ArrowDown,
  ArrowDownToLine,
  ArrowUp,
  ArrowUpToLine,
  ChevronDown,
  ChevronUp,
  Ellipsis,
  GripVertical,
  Hash,
  Search,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import { moveRule, type RouteWorkspace } from "./use-route-set";
import { VirtualList, type ListHandle } from "./virtual-list";

const rowHeight = 36;
const sortType = "application/x-notifyrelay-order";

function useRuleDrag(count: number, move: (from: number, to: number) => void) {
  const [source, setSource] = React.useState<number>();
  const [slot, setSlot] = React.useState<number>();
  const frame = React.useRef(0);
  React.useEffect(() => () => cancelAnimationFrame(frame.current), []);

  function stop() {
    cancelAnimationFrame(frame.current);
    setSlot(undefined);
  }
  function finish() {
    stop();
    setSource(undefined);
  }

  // 目标是两行间的间隙。下移时先移除原行，插入序号随之前移一位。
  function gap(el: HTMLElement, y: number) {
    const offset = el.scrollTop + y - el.getBoundingClientRect().top;
    return Math.max(0, Math.min(count, Math.round(offset / rowHeight)));
  }

  return {
    source,
    slot,
    start(e: React.DragEvent, i: number) {
      e.dataTransfer.effectAllowed = "move";
      e.dataTransfer.setData(sortType, String(i));
      setSource(i);
    },
    finish,
    events: {
      onDragOver(e: React.DragEvent<HTMLDivElement>) {
        if (source === undefined || !e.dataTransfer.types.includes(sortType))
          return;
        e.preventDefault();
        e.dataTransfer.dropEffect = "move";
        const el = e.currentTarget;
        const y = e.clientY;
        const { top, bottom, height } = el.getBoundingClientRect();
        const edge = Math.min(36, height / 3);
        const speed =
          Math.ceil(Math.max(0, y - bottom + edge) / 2) -
          Math.ceil(Math.max(0, top + edge - y) / 2);
        // 鼠标停在边缘时 dragover 触发稀疏，逐帧滚动并按实际偏移更新插入线。
        cancelAnimationFrame(frame.current);
        function scroll() {
          const before = el.scrollTop;
          el.scrollTop += speed;
          setSlot(gap(el, y));
          if (before !== el.scrollTop)
            frame.current = requestAnimationFrame(scroll);
        }
        setSlot(gap(el, y));
        if (speed) frame.current = requestAnimationFrame(scroll);
      },
      onDragLeave(e: React.DragEvent<HTMLDivElement>) {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) stop();
      },
      onDrop(e: React.DragEvent<HTMLDivElement>) {
        if (source === undefined || !e.dataTransfer.types.includes(sortType))
          return;
        e.preventDefault();
        const at = gap(e.currentTarget, e.clientY);
        finish();
        move(source, at > source ? at - 1 : at);
      },
    },
  };
}

function OrderMenu({
  name,
  index,
  count,
  move,
  specify,
}: {
  name: string;
  index: number;
  count: number;
  move: (index: number) => void;
  specify: () => void;
}) {
  useLocale();
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={tr("routes.moreActionsFor") + name}
          title={tr("routes.changeMatchOrder")}
          className="shrink-0 text-muted-foreground"
        >
          <Ellipsis />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" collisionPadding={8}>
        <DropdownMenuItem disabled={!index} onSelect={() => move(index - 1)}>
          <ArrowUp />
          {tr("routes.moveUp")}
        </DropdownMenuItem>
        <DropdownMenuItem
          disabled={index === count - 1}
          onSelect={() => move(index + 1)}
        >
          <ArrowDown />
          {tr("routes.moveDown")}
        </DropdownMenuItem>
        <DropdownMenuItem disabled={!index} onSelect={() => move(0)}>
          <ArrowUpToLine />
          {tr("routes.moveToTop")}
        </DropdownMenuItem>
        <DropdownMenuItem
          disabled={index === count - 1}
          onSelect={() => move(count - 1)}
        >
          <ArrowDownToLine />
          {tr("routes.moveToBottom")}
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem disabled={count < 2} onSelect={specify}>
          <Hash />
          {tr("routes.moveToPosition")}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function RuleOrder({
  list,
  workspace: w,
  locate,
}: {
  list: React.RefObject<ListHandle | null>;
  workspace: RouteWorkspace;
  locate: (id: string) => void;
}) {
  useLocale();
  const [query, setQuery] = React.useState("");
  const term = React.useDeferredValue(query.trim().toLowerCase());
  const [moving, setMoving] = React.useState<number>();
  const [position, setPosition] = React.useState("");
  const movedTo = React.useRef<number>(undefined);
  const items = w.items;
  const names = React.useMemo(
    () => items.map((r) => r.name.toLowerCase()),
    [items],
  );
  // 搜索结果只记录原始序号，列表与拖放始终使用完整的匹配顺序。
  const matches = React.useMemo(() => {
    if (!term) return [];
    if (/^#\d+$/.test(term)) {
      const i = Number(term.slice(1)) - 1;
      return names[i] !== undefined ? [i] : [];
    }
    return names.flatMap((name, i) => (name.includes(term) ? [i] : []));
  }, [term, names]);
  const focused = React.useMemo(
    () => items.findIndex((r) => r.id === w.focus),
    [items, w.focus],
  );
  const current = matches.indexOf(focused);
  const active = Math.max(0, current);
  const hit = matches[active];
  const previousTerm = React.useRef("");
  React.useLayoutEffect(() => {
    // 通过菜单跨屏移动时，优先展示移动后的规则，避免原选中项的序号变化带走视窗。
    if (movedTo.current !== undefined) {
      list.current?.reveal(movedTo.current);
      movedTo.current = undefined;
    } else if (previousTerm.current !== term) {
      if (hit !== undefined) list.current?.reveal(hit);
    } else if (focused >= 0) list.current?.reveal(focused);
    previousTerm.current = term;
  }, [list, focused, w.focus, term, hit, items]);

  function jump(step: number) {
    if (!matches.length || term !== query.trim().toLowerCase()) return;
    const i = matches[(active + step + matches.length) % matches.length];
    list.current?.reveal(i);
    locate(items[i].id!);
  }
  function move(from: number, to: number) {
    const next = moveRule(items, from, to);
    if (next === items) return;
    movedTo.current = to;
    // 调序只改变规则优先级，目标仍按 ID 绑定，直接复用原坐标和通道节点。
    w.commit({ ...w.draft, items: next });
  }
  const drag = useRuleDrag(items.length, move);
  const valid =
    /^\d+$/.test(position) &&
    Number(position) >= 1 &&
    Number(position) <= items.length;

  return (
    <>
      <div className="relative flex items-center gap-1 px-2 pb-1">
        <Search className="pointer-events-none absolute left-4 size-3.5 text-muted-foreground" />
        <Input
          type="search"
          aria-label={tr("routes.searchRules")}
          placeholder={tr("routes.ruleNameOrPosition")}
          className="h-8 min-w-0 pl-7 text-xs"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
          onKeyDown={(e) => {
            if (e.key !== "Enter" || e.nativeEvent.isComposing) return;
            jump(e.shiftKey ? -1 : current < 0 ? 0 : 1);
          }}
        />
      </div>
      {!!term && (
        <div className="flex items-center justify-between px-3 pb-1 text-caption text-muted-foreground">
          <span aria-live="polite" className="tabular-nums">
            {matches.length
              ? tr("routes.matches2", {
                  value1: active + 1,
                  value2: matches.length,
                })
              : tr("routes.noMatchingRules")}
          </span>
          <div className="flex">
            <Button
              variant="ghost"
              size="icon-sm"
              className="size-6"
              aria-label={tr("routes.previousMatch")}
              title={tr("routes.previousMatchShiftEnter")}
              disabled={!matches.length}
              onClick={() => jump(-1)}
            >
              <ChevronUp />
            </Button>
            <Button
              variant="ghost"
              size="icon-sm"
              className="size-6"
              aria-label={tr("routes.nextMatch")}
              title={tr("routes.nextMatchEnter")}
              disabled={!matches.length}
              onClick={() => jump(1)}
            >
              <ChevronDown />
            </Button>
          </div>
        </div>
      )}
      <VirtualList
        ref={list}
        items={items}
        rowHeight={rowHeight}
        label={tr("routes.matchOrderList")}
        empty={tr("routes.noRulesYet")}
        pinned={drag.source}
        insertAt={drag.slot}
        {...drag.events}
        render={(r, i) => (
          <div
            draggable
            onDragStart={(e) => drag.start(e, i)}
            onDragEnd={drag.finish}
            className={cn(
              "flex h-full cursor-grab items-center gap-1 rounded-md px-1 hover:bg-accent active:cursor-grabbing",
              matches.includes(i) && "bg-amber-100/70 dark:bg-amber-500/15",
              matches[active] === i && "ring-1 ring-inset ring-amber-500",
              focused === i &&
                "bg-indigo-50 text-indigo-700 dark:bg-indigo-500/20 dark:text-indigo-200",
              !r.enabled && "text-muted-foreground",
              drag.source === i && "opacity-50",
            )}
          >
            <GripVertical
              aria-label={tr("routes.dragToReorder")}
              className="size-3.5 shrink-0 text-muted-foreground"
            />
            <button
              className="flex h-full min-w-0 flex-1 cursor-pointer items-center gap-2 text-left"
              onClick={() => locate(r.id!)}
              title={r.name}
              aria-current={focused === i}
            >
              <span className="text-caption text-muted-foreground tabular-nums">
                {String(i + 1).padStart(2, "0")}
              </span>
              <span className="truncate">
                {r.name || tr("routes.untitledRule")}
              </span>
            </button>
            <OrderMenu
              name={r.name}
              index={i}
              count={items.length}
              move={(to) => move(i, to)}
              specify={() => {
                setPosition(String(i + 1));
                setMoving(i);
              }}
            />
          </div>
        )}
      />
      <Dialog
        open={moving !== undefined}
        onOpenChange={(open) => {
          if (!open) setMoving(undefined);
        }}
      >
        {moving !== undefined && (
          <DialogContent className="max-w-sm">
            <DialogTitle>{tr("routes.moveToPosition")}</DialogTitle>
            <DialogDescription className="mt-2">
              {tr("routes.moveRule", {
                number: moving + 1,
                name: items[moving].name,
              })}
            </DialogDescription>
            <form
              onSubmit={(e) => {
                e.preventDefault();
                if (!valid) return;
                move(moving, Number(position) - 1);
                setMoving(undefined);
              }}
            >
              <Input
                aria-label={tr("routes.targetPosition")}
                inputMode="numeric"
                autoFocus
                onFocus={(e) => e.target.select()}
                className="mt-3"
                aria-invalid={!valid}
                value={position}
                onChange={(e) => setPosition(e.target.value)}
              />
              <p
                className={cn(
                  "mt-1 text-caption text-muted-foreground",
                  !valid && "text-destructive",
                )}
              >
                {tr("routes.enterAnIntegerBetweenAnd", { max: items.length })}
              </p>
              <DialogFooter>
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => setMoving(undefined)}
                >
                  {tr("common.cancel")}
                </Button>
                <Button
                  type="submit"
                  disabled={!valid || Number(position) === moving + 1}
                >
                  {tr("routes.move")}
                </Button>
              </DialogFooter>
            </form>
          </DialogContent>
        )}
      </Dialog>
    </>
  );
}
