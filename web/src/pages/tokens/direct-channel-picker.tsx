import * as React from "react";
import type { Channel } from "@/api/channels";
import type { APIToken } from "@/api/tokens-deliveries-digests";
import { Checkbox } from "@/components/ui/checkbox";
import { NativeSelect } from "@/components/ui/select";

interface DebugMessage {
  title?: string;
  route_key?: string;
  channel_ids?: string[];
  also_apply_routes?: boolean;
  target_mode?: "routes" | "direct" | "both";
}

function parseMessages(payload: string, batch: boolean, version: "v1" | "v2") {
  try {
    const body = JSON.parse(payload, (_, value: unknown) => {
      // JSON 序列化会改写超大整数，遇到这类正文时保留原文供手工调试。
      if (
        typeof value === "number" &&
        (!Number.isFinite(value) ||
          (Number.isInteger(value) && !Number.isSafeInteger(value)))
      ) {
        throw new Error("unsafe number");
      }
      return value;
    });
    const messages: DebugMessage[] = batch ? body.messages : [body];
    if (
      !Array.isArray(messages) ||
      !messages.length ||
      !messages.every(
        (m) =>
          m &&
          typeof m === "object" &&
          !Array.isArray(m) &&
          (m.route_key === undefined || typeof m.route_key === "string") &&
          (version === "v2"
            ? m.also_apply_routes === undefined &&
              (m.target_mode === undefined ||
                ["routes", "direct", "both"].includes(m.target_mode))
            : m.target_mode === undefined &&
              (m.also_apply_routes === undefined ||
                typeof m.also_apply_routes === "boolean")) &&
          (m.channel_ids === undefined ||
            (Array.isArray(m.channel_ids) &&
              m.channel_ids.every((id) => typeof id === "string"))),
      )
    )
      return null;
    return { body, messages };
  } catch {
    return null;
  }
}

export function DirectChannelPicker({
  version,
  channels,
  token,
  payload,
  batch,
  onChange,
}: {
  version: "v1" | "v2";
  channels: Channel[];
  token?: APIToken;
  payload: string;
  batch: boolean;
  onChange: (value: string) => void;
}) {
  const [index, setIndex] = React.useState(0);
  const parsed = React.useMemo(
    () => parseMessages(payload, batch, version),
    [payload, batch, version],
  );
  if (!parsed) {
    return (
      <p className="text-xs text-muted-foreground">
        无法自动编辑投递目标，请检查 JSON 正文或手动填写 channel_ids。
      </p>
    );
  }

  // 以当前 JSON 为准，切换批次中的消息、手工修改正文时都不保留第二份通道选择状态。
  const selected = Math.min(index, parsed.messages.length - 1);
  const message = parsed.messages[selected]!;
  const ids = message.channel_ids ?? [];
  const available = channels.filter((ch) => !ch.archived_at);
  const matches = (ch: Channel, id: string) =>
    ch.id === id.trim() || (ch.short_id && ch.short_id === id.trim());
  const unknown = ids.filter((id) => !available.some((ch) => matches(ch, id)));
  const applyRoutes =
    version === "v2"
      ? message.target_mode === "both"
      : message.also_apply_routes === true;
  const update = (next: string[], also = applyRoutes) => {
    const edited = { ...message };
    if (next.length) edited.channel_ids = next;
    else delete edited.channel_ids;
    if (version === "v2") {
      if (next.length) edited.target_mode = also ? "both" : "direct";
      else delete edited.target_mode;
    } else if (next.length && also) edited.also_apply_routes = true;
    else delete edited.also_apply_routes;
    const body = batch
      ? {
          ...parsed.body,
          messages: parsed.messages.map((m, i) =>
            i === selected ? edited : m,
          ),
        }
      : edited;
    onChange(JSON.stringify(body, null, 2));
  };
  const conflicting =
    version === "v2" &&
    (ids.length
      ? message.target_mode === "routes" ||
        (!message.target_mode && message.route_key?.trim())
      : message.target_mode === "direct" || message.target_mode === "both");
  const mode = conflicting
    ? "请检查 target_mode"
    : !ids.length
      ? "按路由投递"
      : applyRoutes
        ? "直发并应用路由"
        : "仅直发";
  return (
    <fieldset className="min-w-0 space-y-2 rounded-lg border border-border bg-muted/20 p-3 text-xs">
      <legend className="px-1 font-medium">投递目标 · {mode}</legend>
      {batch && (
        <NativeSelect
          aria-label="选择批次中的消息"
          value={selected}
          onChange={(e) => setIndex(Number(e.target.value))}
        >
          {parsed.messages.map((m, i) => (
            <option key={i} value={i}>
              第 {i + 1} 条{typeof m.title === "string" && ` · ${m.title}`}
            </option>
          ))}
        </NativeSelect>
      )}
      <p className="text-muted-foreground">
        {token
          ? `当前令牌「${token.name}」。`
          : "粘贴令牌后可查看允许直发的通道。"}
        勾选通道自动填写 <code>channel_ids</code>，不选则按路由投递。
      </p>
      <div className="grid max-h-36 gap-2 overflow-y-auto sm:grid-cols-2">
        {available.map((ch) => {
          const checked = ids.some((id) => matches(ch, id));
          const denied =
            token &&
            (!token.scopes.includes("messages:send:direct") ||
              !token.allowed_channel_ids?.includes(ch.id));
          const reason = !ch.enabled ? "已停用" : denied ? "未授权" : "";
          return (
            <label
              key={ch.id}
              className="flex min-w-0 cursor-pointer items-start gap-2 has-disabled:cursor-default has-disabled:opacity-60"
            >
              <Checkbox
                disabled={!checked && !!reason}
                checked={checked}
                onCheckedChange={(on) =>
                  update(
                    on
                      ? [...ids, ch.short_id || ch.id]
                      : ids.filter((id) => !matches(ch, id)),
                  )
                }
              />
              <span className="min-w-0 break-all">
                {ch.name}
                {reason && `（${reason}）`}
                <code className="ml-2 text-muted-foreground">
                  {ch.short_id || ch.id}
                </code>
              </span>
            </label>
          );
        })}
        {!available.length && <span>暂无可用通道</span>}
      </div>
      {unknown.length > 0 && (
        <p
          role="alert"
          className="break-all text-amber-700 dark:text-amber-400"
        >
          无法识别的通道 ID {unknown.join("、")}，请在正文中改用有效的短 ID
          或系统 ID。
        </p>
      )}
      {ids.length > 0 && (
        <label className="flex cursor-pointer items-center gap-2 border-t border-border pt-2">
          <Checkbox
            checked={applyRoutes}
            onCheckedChange={(on) => update(ids, on === true)}
            disabled={
              !applyRoutes &&
              !!token &&
              !token.scopes.includes("messages:send:routes-and-direct")
            }
          />
          同时应用路由（
          {version === "v2" ? 'target_mode: "both"' : "also_apply_routes"}）
          {token &&
            !token.scopes.includes("messages:send:routes-and-direct") &&
            " · 令牌未授权"}
        </label>
      )}
    </fieldset>
  );
}
