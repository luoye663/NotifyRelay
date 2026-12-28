import * as React from "react";

export type ListHandle = {
  reveal: (index: number) => void;
};

type Props<T> = {
  ref?: React.Ref<ListHandle>;
  label: string;
  items: T[];
  rowHeight: number;
  render: (item: T, index: number) => React.ReactNode;
  empty: React.ReactNode;
  pinned?: number;
  insertAt?: number;
} & Pick<
  React.HTMLAttributes<HTMLDivElement>,
  "onDragOver" | "onDragLeave" | "onDrop"
>;

export function VirtualList<T extends { id?: string }>({
  ref,
  label,
  items,
  rowHeight,
  render,
  empty,
  pinned,
  insertAt,
  ...events
}: Props<T>) {
  const viewport = React.useRef<HTMLDivElement>(null);
  const [height, setHeight] = React.useState(240);
  const [top, setTop] = React.useState(0);
  const total = items.length * rowHeight;

  const pending = React.useRef<number>(undefined);
  const reveal = React.useCallback(
    (index: number) => {
      const el = viewport.current!;
      // 隐藏组件库时仍可在画布选择规则，等视窗恢复尺寸后再定位。
      pending.current = el.clientHeight ? undefined : index;
      const size = el.clientHeight || height;
      const start = index * rowHeight;
      if (start >= el.scrollTop && start + rowHeight <= el.scrollTop + size)
        return;
      el.scrollTop = Math.max(
        0,
        Math.min(total - size, start - (size - rowHeight) / 2),
      );
      setTop(el.scrollTop);
    },
    [height, rowHeight, total],
  );

  React.useImperativeHandle(ref, () => ({ reveal }), [reveal]);

  React.useLayoutEffect(() => {
    const el = viewport.current!;
    const measure = () => {
      if (!el.clientHeight) return;
      setHeight(el.clientHeight);
      if (pending.current !== undefined) reveal(pending.current);
      setTop(el.scrollTop);
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [reveal]);

  const offset = Math.min(top, Math.max(0, total - height));
  const first = Math.max(0, Math.floor(offset / rowHeight) - 3);
  const end = Math.min(
    items.length,
    Math.ceil((offset + height) / rowHeight) + 3,
  );
  const indices = Array.from({ length: end - first }, (_, i) => first + i);
  // 原生拖动期间卸载源 DOM 会中止拖动，跨屏时只额外保留这一行。
  if (
    pinned !== undefined &&
    items[pinned] &&
    (pinned < first || pinned >= end)
  )
    indices.push(pinned);

  return (
    <div
      ref={viewport}
      role="list"
      aria-label={label}
      className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-1.5 [overflow-anchor:none]"
      onScroll={(e) => setTop(e.currentTarget.scrollTop)}
      {...events}
    >
      {!items.length ? (
        <p className="p-2 text-xs text-muted-foreground">{empty}</p>
      ) : (
        <div className="relative" style={{ height: total }}>
          {indices.map((i) => (
            <div
              key={items[i].id}
              role="listitem"
              aria-setsize={items.length}
              aria-posinset={i + 1}
              className="absolute inset-x-0"
              style={{ top: i * rowHeight, height: rowHeight }}
            >
              {render(items[i], i)}
            </div>
          ))}
          {insertAt !== undefined && (
            <div
              className="pointer-events-none absolute inset-x-0 h-0.5 bg-indigo-500"
              style={{ top: Math.min(total - 2, insertAt * rowHeight) }}
            />
          )}
        </div>
      )}
    </div>
  );
}
