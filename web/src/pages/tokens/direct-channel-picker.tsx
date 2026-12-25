import type { Channel } from "@/api/channels";
import type { APIToken } from "@/api/tokens-deliveries-digests";
import { Checkbox } from "@/components/ui/checkbox";
import { Button } from "@/components/ui/button";
import {
  targetError,
  type ApiVersion,
  type DebugMessage,
} from "./debug-payload";

export function DirectChannelPicker({
  version,
  channels,
  token,
  message,
  onChange,
}: {
  version: ApiVersion;
  channels: Channel[];
  token?: APIToken;
  message: DebugMessage;
  onChange: (message: DebugMessage) => void;
}) {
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
    onChange(edited);
  };
  const conflict = version === "v2" && targetError(message);
  const modeRequired =
    version === "v2" && ids.length > 0 && !!message.route_key?.trim();
  const mode = !ids.length
    ? "按路由投递"
    : applyRoutes
      ? "直发并应用路由"
      : "仅直发";
  return (
    <fieldset className="min-w-0 space-y-2 rounded-lg border border-border bg-muted/20 p-3 text-xs">
      <legend className="px-1 font-medium">
        投递目标 · {conflict ? "待确认" : mode}
      </legend>
      {conflict && (
        <div
          role="alert"
          className="flex flex-wrap items-center gap-2 text-amber-700 dark:text-amber-400"
        >
          {conflict}
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() => update(ids, false)}
          >
            {ids.length ? "仅直发" : "按路由投递"}
          </Button>
        </div>
      )}
      <p className="text-muted-foreground">
        {token ? `当前令牌「${token.name}」。` : "粘贴令牌后可查看授权。"}
        勾选后填写 <code>channel_ids</code>，不选则走路由。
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
        <label className="flex flex-wrap cursor-pointer items-center gap-2 border-t border-border pt-2">
          <Checkbox
            checked={applyRoutes}
            onCheckedChange={(on) => update(ids, on === true)}
            disabled={
              !applyRoutes &&
              !!token &&
              !token.scopes.includes("messages:send:routes-and-direct")
            }
          />
          同时应用路由
          <code className="text-[11px] text-muted-foreground">
            {version === "v2"
              ? `target_mode: ${message.target_mode ?? (conflict ? "未设置" : "direct")}`
              : "also_apply_routes"}
          </code>
          {modeRequired && <span className="text-destructive">模式必填</span>}
          {token &&
            !token.scopes.includes("messages:send:routes-and-direct") &&
            " · 令牌未授权"}
        </label>
      )}
    </fieldset>
  );
}
