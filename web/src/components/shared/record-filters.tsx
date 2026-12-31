import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { ChevronLeft, ChevronRight, SlidersHorizontal, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect } from "@/components/ui/select";
import {
  datetimeLocalFromMillis,
  displayStatus,
  formatDate,
  millisFromDatetimeLocal,
} from "@/lib/format";
import type { useRecordQuery } from "@/hooks/use-record-query";

type Query = ReturnType<typeof useRecordQuery>;
type Field = {
  key: string;
  label: string;
  placeholder?: string;
  options?: string[];
  maxLength?: number;
};
const messageID = {
  key: "message_id",
  get label() {
    return tr("common.messageId");
  },
  get placeholder() {
    return tr("common.filterByMessageId");
  },
  maxLength: 128,
};
const channel = {
  key: "channel",
  get label() {
    return tr("common.channelId");
  },
  get placeholder() {
    return tr("common.channelSystemId");
  },
  maxLength: 128,
};
const provider = {
  key: "provider",
  get label() {
    return tr("common.provider");
  },
  maxLength: 64,
};
const fields: Record<Query["kind"], Field[]> = {
  messages: [
    {
      key: "q",
      get label() {
        return tr("common.keyword");
      },
      get placeholder() {
        return tr("common.titleBodyOrSource");
      },
      maxLength: 200,
    },
    {
      key: "status",
      get label() {
        return tr("common.messageStatus");
      },
      options: [
        "accepted",
        "routed",
        "aggregated",
        "no_route",
        "completed",
        "partial",
        "failed",
        "cancelled",
      ],
    },
    {
      key: "level",
      get label() {
        return tr("common.level");
      },
      options: ["debug", "info", "success", "warning", "error", "critical"],
    },
    {
      key: "source",
      get label() {
        return tr("common.source");
      },
    },
    {
      key: "route_key",
      get label() {
        return tr("common.routeKey");
      },
    },
    {
      key: "origin",
      get label() {
        return tr("common.ingestionMethod");
      },
      options: ["external", "internal"],
    },
  ],
  deliveries: [
    messageID,
    {
      key: "status",
      get label() {
        return tr("common.deliveryStatus");
      },
      options: [
        "backlog",
        "succeeded_or_dead",
        "pending",
        "processing",
        "retry",
        "succeeded",
        "dead",
        "cancelled",
        "skipped",
      ],
    },
    channel,
    provider,
  ],
  dead: [messageID, channel, provider],
  audit: [
    {
      key: "action",
      get label() {
        return tr("common.action");
      },
      maxLength: 128,
    },
    {
      key: "actor",
      get label() {
        return tr("common.actor");
      },
      options: ["admin", "api_token", "system"],
    },
    {
      key: "resource",
      get label() {
        return tr("common.resourceType");
      },
      maxLength: 64,
    },
  ],
};
const times: Field[] = [
  {
    key: "from_ms",
    get label() {
      return tr("common.startTime");
    },
  },
  {
    key: "to_ms",
    get label() {
      return tr("common.endTime");
    },
  },
];

export function RecordFilters({ records }: { records: Query }) {
  useLocale();
  const { activeFilters, kind, apply } = records;
  const [advanced, setAdvanced] = React.useState(false);
  const [draft, setDraft] = React.useState(activeFilters);
  const [error, setError] = React.useState("");
  const filters: Field[] = [...fields[kind], ...times];
  const entries = filters.filter((f) => activeFilters[f.key]);
  React.useEffect(() => {
    setDraft(activeFilters);
    setError("");
  }, [activeFilters]);

  const submit = (values: Record<string, string>) => {
    if (Number(values.from_ms) > Number(values.to_ms) && values.to_ms) {
      setAdvanced(true);
      setError(tr("common.startTimeCannotBeLaterThan"));
      return;
    }
    setError("");
    apply({
      ...values,
      ...(values.message_id ? { message_id: values.message_id.trim() } : {}),
    });
  };
  const field = ({ key, label, placeholder, options, maxLength }: Field) => {
    const time = key === "from_ms" || key === "to_ms";
    const value = draft[key] ?? "";
    const id = "filter-" + key;
    const onChange = (
      event: React.ChangeEvent<HTMLInputElement | HTMLSelectElement>,
    ) => {
      const next = event.target.value;
      setDraft({
        ...draft,
        [key]: time ? millisFromDatetimeLocal(next) : next,
      });
    };
    return (
      <div key={key} className="min-w-0 space-y-1">
        <Label htmlFor={id}>{label}</Label>
        {options ? (
          <NativeSelect id={id} value={value} onChange={onChange}>
            <option value="">{tr("common.anyField", { label })}</option>
            {options.map((v) => (
              <option key={v} value={v}>
                {displayStatus(v)}
              </option>
            ))}
          </NativeSelect>
        ) : (
          <Input
            id={id}
            className="min-w-0 @max-[14rem]:px-1.5"
            maxLength={maxLength}
            type={time ? "datetime-local" : "text"}
            placeholder={placeholder || label}
            value={time ? datetimeLocalFromMillis(value) : value}
            onChange={onChange}
          />
        )}
      </div>
    );
  };
  return (
    <form
      onSubmit={(e) => {
        e.preventDefault();
        submit(draft);
      }}
      className="@container space-y-3 rounded-lg border bg-card p-3.5 @max-[18rem]/shell:p-2"
    >
      <div className="flex flex-wrap items-end gap-3">
        <div className="grid w-full min-w-0 grid-cols-1 gap-2 @min-[18rem]:grid-cols-2 @xl:flex-1 @xl:grid-cols-[1.6fr_1fr]">
          {fields[kind].slice(0, 2).map(field)}
        </div>
        <div className="flex flex-wrap gap-2 max-sm:w-full">
          <Button
            type="button"
            className="max-sm:flex-1"
            variant="outline"
            aria-expanded={advanced}
            onClick={() => setAdvanced(!advanced)}
          >
            <SlidersHorizontal />
            {tr("common.advancedFilters")}
          </Button>
          <Button type="submit" className="max-sm:flex-1">
            {tr("common.filter")}
          </Button>
        </div>
      </div>
      {advanced && (
        <div className="space-y-3 border-t pt-3">
          <div className="grid gap-3 grid-cols-[repeat(auto-fit,minmax(min(100%,14rem),1fr))]">
            {filters.slice(2).map(field)}
          </div>
          <div className="flex flex-wrap gap-2">
            {[1, 24, 168].map((hours) => (
              <Button
                key={hours}
                type="button"
                size="sm"
                variant="secondary"
                onClick={() => {
                  const now = Date.now();
                  submit({
                    ...draft,
                    from_ms: String(now - hours * 3600000),
                    to_ms: String(now),
                  });
                }}
              >
                {hours === 168
                  ? tr("common.lastWeek")
                  : tr("common.lastHours", { count: hours })}
              </Button>
            ))}
          </div>
        </div>
      )}
      {error && (
        <p role="alert" className="text-sm text-destructive">
          {error}
        </p>
      )}
      {entries.length > 0 && (
        <div className="flex flex-wrap items-center gap-2">
          {entries.map(({ key, label, options }) => {
            const value = activeFilters[key];
            const text = options
              ? displayStatus(value)
              : key.endsWith("_ms") &&
                  Number.isFinite(new Date(Number(value)).getTime())
                ? formatDate(Number(value))
                : value;
            return (
              <button
                type="button"
                key={key}
                aria-label={tr("common.removeFilter", { label })}
                className="inline-flex max-w-full cursor-pointer items-center gap-1 rounded-md bg-secondary px-2 py-1 text-xs hover:bg-accent"
                onClick={() => apply({ ...activeFilters, [key]: "" })}
              >
                <span className="truncate">
                  {label} · {text}
                </span>
                <X className="size-3 shrink-0" />
              </button>
            );
          })}
          <Button
            type="button"
            size="sm"
            variant="ghost"
            onClick={() => apply({})}
          >
            {tr("common.clear")}
          </Button>
        </div>
      )}
    </form>
  );
}

export function RecordPager({
  records,
  next,
  loading,
}: {
  records: Query;
  next: string;
  loading: boolean;
}) {
  useLocale();
  return (
    <div className="flex flex-wrap items-center justify-end gap-2">
      <Button
        variant="outline"
        size="sm"
        disabled={loading || !records.canGoBack}
        onClick={() => records.turn()}
      >
        <ChevronLeft />
        {records.firstOnly && records.canGoBack
          ? tr("common.home")
          : tr("common.previous")}
      </Button>
      <Button
        variant="outline"
        size="sm"
        disabled={loading || !next}
        onClick={() => records.turn(next)}
      >
        {tr("common.next")}
        <ChevronRight />
      </Button>
    </div>
  );
}
