import { useLocale, tr, language } from "@/i18n";
import * as React from "react";
import {
  ChevronDown,
  ChevronRight,
  ListPlus,
  SlidersHorizontal,
  Trash2,
} from "lucide-react";
import type { Channel } from "@/api/channels";
import type { APIToken } from "@/api/tokens-deliveries-digests";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect } from "@/components/ui/select";
import { Textarea } from "@/components/ui/textarea";
import { DirectChannelPicker } from "./direct-channel-picker";
import {
  parseMetadata,
  readDebugPayload,
  syncRouteMode,
  type ApiVersion,
  type DebugMessage,
  type FieldDraft,
} from "./debug-payload";

function localTime(value?: string) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000)
    .toISOString()
    .slice(0, 19);
}

function FieldLabel({
  name,
  children,
  required = false,
}: {
  name: string;
  children: string;
  required?: boolean;
}) {
  useLocale();
  return (
    <Label
      htmlFor={`debug-${name}`}
      className="inline-flex flex-wrap items-center gap-1.5"
    >
      {children}
      <code className="text-caption font-normal text-muted-foreground">
        {name}
      </code>
      {required && (
        <span className="text-caption text-destructive">
          {tr("templates.required")}
        </span>
      )}
    </Label>
  );
}

export function ShowAllFields({
  onClick,
  hint,
}: {
  onClick: () => void;
  hint: string;
}) {
  useLocale();
  return (
    <button
      type="button"
      onClick={onClick}
      className="flex w-full cursor-pointer items-center gap-2 rounded-lg border border-dashed border-ring/40 bg-ring/5 px-3 py-2.5 text-left text-xs transition-colors hover:border-ring hover:bg-ring/10 focus-visible:outline-ring"
    >
      <SlidersHorizontal className="size-4 shrink-0 text-ring" />
      <span className="shrink-0 font-medium text-ring">
        {tr("tokens.switchToAllFields")}
      </span>
      <span className="min-w-0 text-muted-foreground">{hint}</span>
      <ChevronRight className="ml-auto size-4 shrink-0 text-ring" />
    </button>
  );
}

export function MoreFields({
  count,
  hint,
  hidden,
  children,
}: {
  count: number;
  hint: string;
  hidden: boolean;
  children: React.ReactNode;
}) {
  useLocale();
  return (
    <details
      hidden={hidden}
      className="group min-w-0 rounded-lg border border-border sm:col-span-2"
    >
      <summary className="flex cursor-pointer list-none items-center gap-2 px-3 py-2.5 text-xs font-medium">
        <ChevronDown className="size-4 shrink-0 transition-transform group-open:rotate-180" />
        <span className="shrink-0">{tr("tokens.moreOptionalFields")}</span>
        <span className="truncate font-normal text-muted-foreground">
          {hint}
        </span>
        {count > 0 && (
          <span className="ml-auto shrink-0 text-muted-foreground">
            {tr("tokens.filled")} {count}
          </span>
        )}
      </summary>
      <div className="grid min-w-0 gap-3 border-t border-border p-3 sm:grid-cols-2">
        {children}
      </div>
    </details>
  );
}

interface RequestFieldsProps {
  payload: string;
  requiredOnly: boolean;
  onShowAll: () => void;
  simple: boolean;
  batch: boolean;
  version: ApiVersion;
  channels: Channel[];
  token?: APIToken;
  draft: FieldDraft;
  invalidMetadata: boolean;
  setDraft: (draft: FieldDraft) => void;
  onChange: (value: string) => void;
}

export function RequestFields({
  payload,
  requiredOnly,
  onShowAll,
  simple,
  batch,
  version,
  channels,
  token,
  draft,
  invalidMetadata,
  setDraft,
  onChange,
}: RequestFieldsProps) {
  useLocale();
  const [index, setIndex] = React.useState(0);
  const parsed = React.useMemo(
    () => readDebugPayload(payload, simple, batch, version),
    [payload, simple, batch, version],
  );
  if (!parsed)
    return (
      <div
        role="alert"
        className="rounded-lg border border-amber-300 bg-amber-50 p-4 text-sm dark:border-amber-700 dark:bg-amber-950/40"
      >
        <p className="font-medium">{tr("tokens.formSyncPaused")}</p>
        <p className="mt-1 text-xs leading-5">
          {simple
            ? tr("tokens.checkRawParametersForDuplicatesOr")
            : tr("tokens.checkJsonStructureFieldTypesAnd")}
          {tr("tokens.rawInputPreservedSyncResumesAfter")}
        </p>
      </div>
    );

  // 表单和通道选择器共享当前消息，只替换被编辑的条目，保留手写字段和批次参数。
  const { body, messages } = parsed;
  const selected = Math.min(index, messages.length - 1);
  const message = messages[selected]!;
  const write = (edited: DebugMessage) => {
    if (simple) {
      const params = new URLSearchParams();
      for (const [key, value] of Object.entries(edited)) {
        if (typeof value === "string" && value !== "") params.set(key, value);
      }
      onChange(params.toString());
      return;
    }
    const request = batch
      ? {
          ...body,
          messages: messages.map((item, i) => (i === selected ? edited : item)),
        }
      : edited;
    onChange(JSON.stringify(request, null, 2));
  };
  function setField<K extends keyof DebugMessage>(
    key: K,
    value: DebugMessage[K],
  ) {
    const next = { ...message };
    if (value === "" || value === undefined) delete next[key];
    else next[key] = value;
    if (key === "route_key") syncRouteMode(next, version);
    write(next);
  }
  const select = (next: number) => {
    setIndex(next);
    setDraft({});
  };
  const contentBytes = new TextEncoder().encode(message.content ?? "").length;
  const metadata =
    draft.metadata ??
    (message.metadata ? JSON.stringify(message.metadata, null, 2) : "");
  const extraCount = [
    message.content_format,
    message.level,
    message.source,
    message.group_key,
    message.tags,
    message.url,
    message.metadata,
    message.idempotency_key,
    message.scheduled_at,
    message.expires_at,
  ].filter(Boolean).length;

  const textField = (
    name:
      | "title"
      | "source"
      | "route_key"
      | "group_key"
      | "url"
      | "idempotency_key",
    label: string,
    placeholder: string,
  ) => (
    <div className="min-w-0 space-y-1.5">
      <FieldLabel name={name}>{label}</FieldLabel>
      <Input
        id={`debug-${name}`}
        placeholder={placeholder}
        value={message[name] ?? ""}
        onChange={(e) => setField(name, e.target.value)}
      />
    </div>
  );
  const selectField = (
    name: "level" | "content_format",
    label: string,
    options: string[],
    fallback: string,
  ) => (
    <div className="min-w-0 space-y-1.5">
      <FieldLabel name={name}>{label}</FieldLabel>
      <NativeSelect
        id={`debug-${name}`}
        value={message[name] ?? ""}
        onChange={(e) => setField(name, e.target.value)}
      >
        <option value="">{tr("tokens.default", { value: fallback })}</option>
        {options.map((option) => (
          <option key={option}>{option}</option>
        ))}
      </NativeSelect>
    </div>
  );
  const timeField = (name: "scheduled_at" | "expires_at", label: string) => (
    <div className="min-w-0 space-y-1.5">
      <FieldLabel name={name}>{label}</FieldLabel>
      <Input
        id={`debug-${name}`}
        type="datetime-local"
        step="1"
        className="min-w-0 px-2 text-xs"
        value={localTime(message[name])}
        onChange={(e) => {
          const value = e.target.value;
          setField(name, value ? new Date(value).toISOString() : undefined);
        }}
      />
    </div>
  );
  return (
    <section
      aria-label={tr("tokens.requestFields")}
      className="min-w-0 space-y-3"
    >
      <div className="flex items-center justify-between gap-2">
        <h3 className="text-sm font-semibold">
          {tr("tokens.requestFields")}{" "}
          <span className="ml-1 text-caption font-normal text-muted-foreground">
            {requiredOnly
              ? tr("tokens.routeKeyIsOptional")
              : tr("tokens.unmarkedFieldsAreOptional")}
          </span>
        </h3>
        <Button
          variant="ghost"
          size="sm"
          type="button"
          onClick={() => {
            setDraft({});
            write({});
          }}
        >
          {batch ? tr("tokens.clearMessage") : tr("tokens.clearFields")}
        </Button>
      </div>
      {batch && (
        <div className="space-y-2 rounded-lg border border-border bg-muted/30 p-2.5">
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <FieldLabel name="messages" required>
              {tr("tokens.messageList")}
            </FieldLabel>
            {(!requiredOnly || version === "v1") && (
              <label className="inline-flex items-center gap-1.5 text-muted-foreground">
                <input
                  type="checkbox"
                  checked={requiredOnly || body.atomic === true}
                  disabled={
                    requiredOnly || (version === "v1" && body.atomic === true)
                  }
                  onChange={(e) =>
                    onChange(
                      JSON.stringify(
                        {
                          ...body,
                          atomic: e.target.checked ? true : undefined,
                        },
                        null,
                        2,
                      ),
                    )
                  }
                />
                {version === "v1"
                  ? tr("tokens.atomicTrueRequired")
                  : tr("tokens.sendAtomicTrueExplicitly")}
              </label>
            )}
          </div>
          <div className="flex items-center gap-1.5">
            <div className="min-w-0 flex-1">
              <NativeSelect
                id="debug-messages"
                aria-label={tr("tokens.selectAMessageInThisBatch")}
                disabled={invalidMetadata}
                value={selected}
                onChange={(e) => select(Number(e.target.value))}
              >
                {messages.map((item, i) => (
                  <option key={i} value={i}>
                    {tr("tokens.no")} {i + 1} / {messages.length}{" "}
                    {tr("channels.events")}
                    {!requiredOnly && item.title && ` · ${item.title}`}
                  </option>
                ))}
              </NativeSelect>
            </div>
            <Button
              type="button"
              size="sm"
              variant="outline"
              disabled={invalidMetadata || messages.length >= 500}
              onClick={() => {
                select(messages.length);
                onChange(
                  JSON.stringify(
                    { ...body, messages: [...messages, {}] },
                    null,
                    2,
                  ),
                );
              }}
            >
              <ListPlus />
              {tr("tokens.addMessage")}
            </Button>
            <Button
              type="button"
              size="icon"
              variant="ghost"
              aria-label={tr("tokens.deleteCurrentMessage")}
              title={tr("tokens.deleteCurrentMessage")}
              disabled={invalidMetadata || messages.length === 1}
              onClick={() => {
                select(Math.min(selected, messages.length - 2));
                onChange(
                  JSON.stringify(
                    {
                      ...body,
                      messages: messages.filter((_, i) => i !== selected),
                    },
                    null,
                    2,
                  ),
                );
              }}
            >
              <Trash2 />
            </Button>
          </div>
        </div>
      )}
      <div
        className={
          requiredOnly ? undefined : "grid min-w-0 gap-3 sm:grid-cols-2"
        }
      >
        {!requiredOnly &&
          textField(
            "title",
            tr("routes.title"),
            tr("tokens.eGDeploymentComplete"),
          )}
        {textField(
          "route_key",
          tr("common.routeKey"),
          tr("tokens.useTokenDefaultIfBlank"),
        )}
      </div>
      <div className="space-y-1.5">
        <div className="flex items-center justify-between">
          <FieldLabel name="content" required>
            {tr("templates.body2")}
          </FieldLabel>
          <span
            className={
              contentBytes > 65536
                ? "text-xs text-destructive"
                : "text-caption tabular-nums text-muted-foreground"
            }
          >
            {contentBytes.toLocaleString(language())} {tr("tokens.bytes")}
          </span>
        </div>
        <Textarea
          required
          id="debug-content"
          placeholder={tr("tokens.enterMessageBody")}
          value={message.content ?? ""}
          onChange={(e) => setField("content", e.target.value)}
          aria-invalid={contentBytes > 65536}
        />
      </div>
      {simple &&
        !requiredOnly &&
        textField("group_key", tr("tokens.groupKey"), tr("tokens.eGHostCpu"))}
      {!simple && (
        <>
          <DirectChannelPicker
            version={version}
            summaryOnly={requiredOnly}
            channels={channels}
            token={token}
            message={message}
            onChange={write}
          />
          <MoreFields
            hidden={requiredOnly}
            count={extraCount}
            hint={tr("tokens.formatLevelSourceGroupingTagsAnd")}
          >
            {selectField(
              "content_format",
              tr("tokens.bodyFormat"),
              ["text", "markdown"],
              "text",
            )}
            {selectField(
              "level",
              tr("common.level"),
              ["debug", "info", "success", "warning", "error", "critical"],
              "info",
            )}
            {textField("source", tr("common.source"), tr("tokens.eGMonitor"))}
            {textField(
              "group_key",
              tr("tokens.groupKey"),
              tr("tokens.eGHostCpu"),
            )}
            <div className="sm:col-span-2">
              {textField("url", tr("templates.link"), "https://example.com")}
            </div>
            <div className="space-y-1.5">
              <FieldLabel name="tags">{tr("messages.tags")}</FieldLabel>
              <Input
                id="debug-tags"
                value={draft.tags ?? message.tags?.join(", ") ?? ""}
                placeholder={tr("tokens.commaSeparatedEGProdApi")}
                onChange={(e) => {
                  const tags = e.target.value;
                  setDraft({ ...draft, tags });
                  const list = tags
                    .split(/[,，]/)
                    .map((s) => s.trim())
                    .filter(Boolean);
                  setField("tags", list.length ? list : undefined);
                }}
              />
            </div>
            {textField(
              "idempotency_key",
              tr("tokens.idempotencyKey"),
              tr("tokens.uniqueForThisToken"),
            )}
            <div className="space-y-1.5 sm:col-span-2">
              <FieldLabel name="metadata">{tr("tokens.metadata")}</FieldLabel>
              <Textarea
                id="debug-metadata"
                spellCheck={false}
                className="font-mono text-xs"
                placeholder='{"service":"api"}'
                aria-invalid={invalidMetadata}
                value={metadata}
                onChange={(e) => {
                  const metadata = e.target.value;
                  setDraft({ ...draft, metadata });
                  if (!metadata.trim()) setField("metadata", undefined);
                  else {
                    const value = parseMetadata(metadata);
                    if (value) setField("metadata", value);
                  }
                }}
              />
              {invalidMetadata && (
                <p className="text-xs text-destructive">
                  {tr("tokens.enterAValidJsonObjectFor")}
                </p>
              )}
            </div>
            {timeField("scheduled_at", tr("tokens.scheduleDelivery"))}
            {timeField("expires_at", tr("tokens.expiresAt"))}
            <p className="text-caption text-muted-foreground sm:col-span-2">
              {tr("tokens.selectLocalTimeForConversionTo")}
            </p>
          </MoreFields>
        </>
      )}
      {requiredOnly && (
        <ShowAllFields
          onClick={onShowAll}
          hint={
            message.title || extraCount || message.channel_ids?.length
              ? tr("tokens.optionalFieldsExcluded")
              : simple
                ? tr("tokens.titleGroupKey")
                : tr("tokens.titleDirectChannelsLevelAndMore")
          }
        />
      )}
    </section>
  );
}
