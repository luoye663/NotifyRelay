import * as React from "react";
import { ChevronRight, Link2 } from "lucide-react";
import type { Channel } from "@/api/channels";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
  DialogTrigger,
} from "@/components/ui/dialog";
import { tr, useLocale } from "@/i18n";
import { cn } from "@/lib/utils";
import { PerformanceDetails } from "./agent-performance";

export function LinkedChannelsDialog({
  groupName,
  channels,
}: {
  groupName: string;
  channels: Channel[];
}) {
  useLocale();
  const [selected, setSelected] = React.useState<Channel>();
  const title = React.useRef<HTMLHeadingElement>(null);
  const countLabel = tr("agents.channels", { count: channels.length });

  return (
    <Dialog
      onOpenChange={(open) => {
        if (!open) setSelected(undefined);
      }}
    >
      <DialogTrigger asChild>
        <Button
          type="button"
          size="sm"
          variant="secondary"
          className="h-6 gap-1 rounded-md bg-muted px-2 text-caption font-normal text-muted-foreground tabular-nums hover:bg-muted-foreground/15 hover:text-foreground [&_svg]:size-3.5"
          aria-label={tr("agents.viewLinkedChannels", {
            group: groupName,
            countLabel,
          })}
        >
          <Link2 aria-hidden />
          {countLabel}
        </Button>
      </DialogTrigger>
      <DialogContent
        className={cn(
          "flex flex-col overflow-hidden",
          selected ? "sm:max-w-2xl" : "max-w-[30rem]",
        )}
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          title.current?.focus();
        }}
      >
        {selected ? (
          <PerformanceDetails
            channel={selected}
            onBack={() => setSelected(undefined)}
          />
        ) : (
          <DialogHeader className="mb-3">
            <DialogTitle ref={title} tabIndex={-1} className="outline-none">
              {tr("agents.linkedChannels")}
            </DialogTitle>
            <DialogDescription className="text-label">
              {groupName} · {countLabel}
            </DialogDescription>
          </DialogHeader>
        )}
        <ChannelList
          channels={channels}
          hidden={!!selected}
          onSelect={setSelected}
        />
      </DialogContent>
    </Dialog>
  );
}

function ChannelList({
  channels,
  hidden,
  onSelect,
}: {
  channels: Channel[];
  hidden: boolean;
  onSelect: (channel: Channel) => void;
}) {
  useLocale();
  const list = React.useRef<HTMLUListElement>(null);
  const previous = React.useRef<{ row: HTMLButtonElement; top: number } | null>(
    null,
  );
  const hasPerformance = channels.some(
    (c) => c.provider_type !== "notifyrelay",
  );

  // 在同一弹窗中切换视图，返回时恢复选中行的焦点和长列表原来的滚动位置。
  React.useLayoutEffect(() => {
    if (hidden || !list.current || !previous.current) return;
    list.current.scrollTop = previous.current.top;
    previous.current.row.focus({ preventScroll: true });
    previous.current = null;
  }, [hidden]);

  return (
    <>
      {!hidden && hasPerformance && (
        <p className="mb-1.5 text-caption text-muted-foreground">
          {tr("agents.selectChannelForPerformance")}
        </p>
      )}
      <ul
        ref={list}
        hidden={hidden}
        tabIndex={hasPerformance ? undefined : 0}
        className="-mx-2 min-h-0 space-y-1 overflow-y-auto overscroll-contain text-sm"
      >
        {channels.map((channel) => (
          <li key={channel.id}>
            {channel.provider_type === "notifyrelay" ? (
              <div className="flex min-h-11 items-center justify-between gap-3 px-2 py-2">
                <span className="min-w-0 wrap-anywhere">{channel.name}</span>
                <span className="shrink-0 text-caption text-muted-foreground">
                  {tr("agents.nativePush")}
                </span>
              </div>
            ) : (
              <button
                type="button"
                className="flex min-h-11 w-full cursor-pointer items-center justify-between gap-3 rounded-md px-2 py-2 text-left hover:bg-accent focus-visible:bg-accent focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"
                aria-label={tr("agents.performanceFor", { name: channel.name })}
                onClick={(event) => {
                  previous.current = {
                    row: event.currentTarget,
                    top: list.current?.scrollTop ?? 0,
                  };
                  onSelect(channel);
                }}
              >
                <span className="min-w-0 wrap-anywhere">{channel.name}</span>
                <ChevronRight
                  aria-hidden
                  className="size-4 shrink-0 text-muted-foreground"
                />
              </button>
            )}
          </li>
        ))}
      </ul>
    </>
  );
}
