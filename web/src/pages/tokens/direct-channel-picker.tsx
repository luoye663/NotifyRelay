import { useLocale, tr } from "@/i18n";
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
  summaryOnly,
  channels,
  token,
  message,
  onChange,
}: {
  version: ApiVersion;
  summaryOnly: boolean;
  channels: Channel[];
  token?: APIToken;
  message: DebugMessage;
  onChange: (message: DebugMessage) => void;
}) {
  useLocale();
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
      // 仅选通道时接口默认直发，同时填写路由键才需要显式指定 direct。
      if (next.length && also) edited.target_mode = "both";
      else if (next.length && edited.route_key?.trim())
        edited.target_mode = "direct";
      else delete edited.target_mode;
    } else if (next.length && also) edited.also_apply_routes = true;
    else delete edited.also_apply_routes;
    onChange(edited);
  };
  const conflict = version === "v2" && targetError(message);
  const modeRequired =
    version === "v2" && ids.length > 0 && !!message.route_key?.trim();
  const mode = !ids.length
    ? tr("tokens.routeDelivery")
    : applyRoutes
      ? tr("tokens.directAndRouted")
      : tr("tokens.directOnly");
  // 必填模式按路由投递。列出完整草稿里暂不生效的通道，方便核对收件目标。
  if (summaryOnly) {
    if (!ids.length) return null;
    return (
      <div className="space-y-1 rounded-lg border border-border bg-muted/20 px-3 py-2 text-xs">
        <p className="font-medium text-amber-700 dark:text-amber-400">
          {tr("tokens.usingRoutesTheseChannelsWillNot")}{" "}
          {tr("agents.channels", { count: ids.length })}
        </p>
        <ul
          aria-label={tr("tokens.excludedDirectChannels")}
          className="max-h-36 divide-y divide-border overflow-y-auto"
        >
          {ids.map((id, index) => {
            const channel = channels.find((ch) => matches(ch, id));
            const status = !channel
              ? tr("tokens.unrecognizedChannel")
              : channel.archived_at
                ? tr("channels.archived")
                : !channel.enabled
                  ? tr("agents.disabled")
                  : "";
            return (
              <li
                key={index}
                className="flex flex-wrap items-center justify-between gap-x-3 gap-y-0.5 break-all py-1.5"
              >
                <span>
                  {channel?.name}
                  {status && (
                    <span className="text-amber-700 dark:text-amber-400">
                      {channel
                        ? tr("common.inParentheses", { text: status })
                        : status}
                    </span>
                  )}
                </span>
                <code className="text-caption text-muted-foreground">{id}</code>
              </li>
            );
          })}
        </ul>
      </div>
    );
  }
  return (
    <fieldset className="min-w-0 space-y-2 rounded-lg border border-border bg-muted/20 p-3 text-xs">
      <legend className="px-1 font-medium">
        {tr("tokens.deliveryTargets")}{" "}
        {conflict ? tr("tokens.unconfirmed") : mode}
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
            {ids.length ? tr("tokens.directOnly") : tr("tokens.routeDelivery")}
          </Button>
        </div>
      )}
      <p className="text-muted-foreground">
        {token
          ? tr("tokens.currentToken", { value1: token.name })
          : tr("tokens.pasteATokenToViewPermissions")}
        {tr("tokens.selectToSet")} <code>channel_ids</code>
        {tr("tokens.leaveUncheckedToUseRoutes")}
      </p>
      <div className="grid max-h-36 gap-2 overflow-y-auto sm:grid-cols-2">
        {available.map((ch) => {
          const checked = ids.some((id) => matches(ch, id));
          const denied =
            token &&
            (!token.scopes.includes("messages:send:direct") ||
              !token.allowed_channel_ids?.includes(ch.id));
          const reason = !ch.enabled
            ? tr("agents.disabled")
            : denied
              ? tr("tokens.unauthorized")
              : "";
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
                {reason && tr("common.inParentheses", { text: reason })}
                <code className="ml-2 text-muted-foreground">
                  {ch.short_id || ch.id}
                </code>
              </span>
            </label>
          );
        })}
        {!available.length && <span>{tr("tokens.noAvailableChannels")}</span>}
      </div>
      {unknown.length > 0 && (
        <p
          role="alert"
          className="break-all text-amber-700 dark:text-amber-400"
        >
          {tr("tokens.unrecognizedChannelId")}{" "}
          {unknown.join(tr("common.listSeparator"))}
          {tr("tokens.enterAValidShortOrSystem")}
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
          {tr("tokens.alsoApplyRoutes")}
          <code className="text-caption text-muted-foreground">
            {version === "v2"
              ? `target_mode: ${message.target_mode ?? (conflict ? tr("tokens.notSet") : tr("tokens.directDefault"))}`
              : "also_apply_routes"}
          </code>
          {modeRequired && (
            <span className="text-destructive">
              {tr("tokens.modeRequired")}
            </span>
          )}
          {token &&
            !token.scopes.includes("messages:send:routes-and-direct") &&
            tr("tokens.tokenLacksPermission")}
        </label>
      )}
    </fieldset>
  );
}
