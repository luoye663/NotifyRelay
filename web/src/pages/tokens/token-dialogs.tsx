import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { Check, Copy, KeyRound, Loader2, Lock } from "lucide-react";
import { toast } from "sonner";
import type { Channel } from "@/api/channels";
import {
  TOKEN_SCOPES,
  type APIToken,
  type TokenInput,
  type TokenScope,
} from "@/api/tokens-deliveries-digests";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ChannelID } from "@/components/shared/channel-id";
import { ErrorAlert } from "@/components/shared/page-header";
import { describeRatePerSecond } from "@/lib/format";

const DEFAULTS: TokenInput = {
  name: "",
  scopes: ["messages:send", "messages:read:self"],
  allowed_channel_ids: [],
  default_route_key: "",
  reject_if_no_route: false,
  rate_per_second: 100,
  burst: 200,
  enabled: true,
  expires_at: null,
};

function toLocalInput(value: string | null) {
  if (!value) return "";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return "";
  const pad = (part: number) => String(part).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

export function TokenFormDialog({
  open,
  item,
  channels,
  busy,
  error,
  onClose,
  onSubmit,
}: {
  open: boolean;
  item: APIToken | null;
  channels: Channel[];
  busy: boolean;
  error: string;
  onClose: () => void;
  onSubmit: (input: TokenInput) => void;
}) {
  useLocale();
  const [form, setForm] = React.useState<TokenInput>(DEFAULTS);
  const [expiresLocal, setExpiresLocal] = React.useState("");

  React.useEffect(() => {
    if (!open) return;
    setForm({
      name: item?.name ?? DEFAULTS.name,
      scopes: [...(item?.scopes ?? DEFAULTS.scopes)],
      allowed_channel_ids: [...(item?.allowed_channel_ids ?? [])],
      default_route_key: item?.default_route_key ?? DEFAULTS.default_route_key,
      reject_if_no_route:
        item?.reject_if_no_route ?? DEFAULTS.reject_if_no_route,
      rate_per_second: item?.rate_per_second ?? DEFAULTS.rate_per_second,
      burst: item?.burst ?? DEFAULTS.burst,
      enabled: item?.enabled ?? DEFAULTS.enabled,
      expires_at: item?.expires_at ?? null,
    });
    setExpiresLocal(toLocalInput(item?.expires_at ?? null));
  }, [open, item]);

  const editing = Boolean(item);
  const directEnabled = form.scopes.includes("messages:send:direct");
  const available = channels.filter((ch) => !ch.archived_at);
  const availableIDs = new Set(available.map((ch) => ch.id));
  const staleIDs = form.allowed_channel_ids.filter(
    (id) => !availableIDs.has(id),
  );
  let directError = "";
  if (directEnabled) {
    if (staleIDs.length)
      directError = tr("tokens.removeArchivedOrMissingChannels");
    else if (!form.allowed_channel_ids.length)
      directError = tr("tokens.selectAtLeastOneAllowedDirect");
    else if (form.allowed_channel_ids.length > 500)
      directError = tr("tokens.maximumDirectChannels");
  }
  // HTML maxlength 按 UTF-16 计数，改用与服务端一致的 Unicode 码点数。
  const routeKeyTooLong =
    Array.from(form.default_route_key.trim()).length > 256;
  const canSubmit =
    form.name.trim().length > 0 &&
    form.scopes.length > 0 &&
    !directError &&
    !routeKeyTooLong;

  // 勾选和授权始终绑定系统 ID，短 ID 只用于调用方填写消息。
  const toggleChannel = (id: string, checked: boolean) =>
    setForm((prev) => ({
      ...prev,
      allowed_channel_ids: checked
        ? [...prev.allowed_channel_ids, id]
        : prev.allowed_channel_ids.filter((item) => item !== id),
    }));

  const toggleScope = (scope: TokenScope) => {
    setForm((prev) => {
      const has = prev.scopes.includes(scope);
      let nextScopes = [...prev.scopes];
      let nextAllowed = [...prev.allowed_channel_ids];
      if (has) {
        nextScopes = nextScopes.filter((s) => s !== scope);
        if (scope === "messages:send") {
          nextScopes = nextScopes.filter(
            (s) =>
              s !== "messages:send:direct" &&
              s !== "messages:send:routes-and-direct",
          );
          nextAllowed = [];
        }
        if (scope === "messages:send:direct") {
          nextScopes = nextScopes.filter(
            (s) => s !== "messages:send:routes-and-direct",
          );
          nextAllowed = [];
        }
      } else {
        const add = (s: TokenScope) => {
          if (!nextScopes.includes(s)) nextScopes.push(s);
        };
        add(scope);
        if (scope === "messages:send:direct") add("messages:send");
        if (scope === "messages:send:routes-and-direct") {
          add("messages:send");
          add("messages:send:direct");
        }
      }
      return {
        ...prev,
        scopes: nextScopes,
        allowed_channel_ids: nextAllowed,
      };
    });
  };

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!canSubmit) return;
    onSubmit({
      name: form.name.trim(),
      scopes: [...form.scopes],
      allowed_channel_ids: [...form.allowed_channel_ids],
      default_route_key: form.default_route_key.trim(),
      reject_if_no_route: form.reject_if_no_route,
      rate_per_second: form.rate_per_second,
      burst: form.burst,
      enabled: form.enabled,
      expires_at: expiresLocal ? new Date(expiresLocal).toISOString() : null,
    });
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy) onClose();
      }}
    >
      <DialogContent className="max-w-2xl">
        <DialogHeader>
          <p className="text-caption font-medium text-muted-foreground">
            {tr("tokens.accessControl")}
          </p>
          <DialogTitle>
            {editing
              ? tr("tokens.editAccessToken")
              : tr("tokens.createAccessToken")}
          </DialogTitle>
          <DialogDescription>
            {tr("tokens.choosePermittedActionsDeliveryModesAnd")}
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={handleSubmit} className="mt-3 min-w-0 space-y-4">
          {/* Basic info */}
          <div className="space-y-3">
            <h3 className="text-xs font-semibold text-foreground">
              {tr("templates.basics")}
            </h3>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="tok-name">{tr("tokens.name")}</Label>
                <Input
                  id="tok-name"
                  required
                  maxLength={128}
                  placeholder={tr("tokens.eGProductionDeployments")}
                  value={form.name}
                  onChange={(e) =>
                    setForm((p) => ({ ...p, name: e.target.value }))
                  }
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="tok-exp">{tr("tokens.expiresAt")}</Label>
                <Input
                  id="tok-exp"
                  type="datetime-local"
                  value={expiresLocal}
                  onChange={(e) => setExpiresLocal(e.target.value)}
                />
                <p className="text-caption text-muted-foreground">
                  {tr("tokens.leaveBlankForNoExpiration")}
                </p>
              </div>
              {editing && (
                <div className="flex items-center">
                  <label className="inline-flex cursor-pointer items-center gap-2 text-sm">
                    <Checkbox
                      checked={Boolean(form.enabled)}
                      onCheckedChange={(c) =>
                        setForm((p) => ({ ...p, enabled: c === true }))
                      }
                    />
                    {tr("tokens.enableToken")}
                  </label>
                </div>
              )}
            </div>
          </div>

          {/* Scopes */}
          <div className="space-y-2.5 border-t border-border pt-4">
            <h3 className="text-xs font-semibold text-foreground">
              {tr("tokens.basicScopes")}
            </h3>
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {TOKEN_SCOPES.filter(
                ({ value }) =>
                  value === "messages:send" || value === "messages:read:self",
              ).map((scope) => (
                <label
                  key={scope.value}
                  className="flex cursor-pointer items-start gap-2.5 rounded-lg border border-border bg-muted/20 p-3 transition-colors hover:bg-muted/40"
                >
                  <Checkbox
                    className="mt-0.5"
                    checked={form.scopes.includes(scope.value)}
                    onCheckedChange={() => toggleScope(scope.value)}
                  />
                  <span className="min-w-0 space-y-0.5">
                    <span className="block text-xs font-medium text-foreground">
                      {scope.name}
                    </span>
                    <code className="block truncate text-caption text-muted-foreground">
                      {scope.value}
                    </code>
                    <span className="block text-caption text-muted-foreground">
                      {scope.description}
                    </span>
                  </span>
                </label>
              ))}
            </div>
            {form.scopes.length === 0 && (
              <p
                role="alert"
                className="text-xs text-rose-600 dark:text-rose-400"
              >
                {tr("tokens.selectAtLeastOneScope")}
              </p>
            )}
          </div>

          {/* Routing & direct send */}
          <div className="space-y-3 border-t border-border pt-4">
            <h3 className="text-xs font-semibold text-foreground">
              {tr("tokens.routingSettings")}
            </h3>
            <p className="text-xs text-muted-foreground">
              {tr("tokens.rulesSelectTargetsAndTemplatesWhen")}{" "}
              <code>route_key</code>{" "}
              {tr("tokens.isOmittedTheDefaultBelowApplies")}
            </p>
            <div className="space-y-1.5">
              <Label htmlFor="tok-route-key">
                {tr("tokens.defaultRouteKey")}
              </Label>
              <Input
                id="tok-route-key"
                aria-invalid={routeKeyTooLong}
                placeholder={tr("tokens.eGOperations")}
                className="font-mono text-xs"
                value={form.default_route_key}
                onChange={(e) =>
                  setForm((p) => ({ ...p, default_route_key: e.target.value }))
                }
              />
              {routeKeyTooLong && (
                <p role="alert" className="text-xs text-destructive">
                  {tr("tokens.defaultRouteKeyCannotExceedCharacters")}
                </p>
              )}
            </div>
            <label className="inline-flex cursor-pointer items-center gap-2 text-xs">
              <Checkbox
                checked={form.reject_if_no_route}
                onCheckedChange={(c) =>
                  setForm((p) => ({ ...p, reject_if_no_route: c === true }))
                }
              />
              {tr("tokens.rejectIfNoDeliverableTarget")}
            </label>
          </div>

          <div className="space-y-3 border-t border-border pt-4 text-xs">
            <h3 className="font-semibold">{tr("common.directDelivery")}</h3>
            <label className="flex cursor-pointer items-center gap-2">
              <Checkbox
                checked={directEnabled}
                onCheckedChange={() => toggleScope("messages:send:direct")}
              />
              {tr("tokens.allowChannelSelectionViaChannelIds")}
            </label>
            <p className="text-muted-foreground">
              {tr("tokens.alsoGrantsSendPermissionDirectDelivery")}
            </p>
            {directEnabled && (
              <>
                <fieldset className="min-w-0 space-y-2 rounded-lg border border-border p-3">
                  <legend className="px-1 font-medium">
                    {tr("tokens.allowedDirectChannels")}
                  </legend>
                  <p className="text-muted-foreground">
                    {tr("tokens.copyIdsInto")} <code>channel_ids</code>
                    {tr("tokens.thisListOnlyConstrainsExplicitlySelected")}
                  </p>
                  <div className="max-h-52 divide-y divide-border overflow-y-auto">
                    {staleIDs.map((id) => (
                      <div
                        key={id}
                        className="flex items-center justify-between gap-2 py-1"
                      >
                        <span className="break-all text-muted-foreground">
                          {channels.find((ch) => ch.id === id)?.name ?? id}
                          {tr("tokens.archivedOrMissing")}
                        </span>
                        <Button
                          type="button"
                          size="sm"
                          variant="ghost"
                          onClick={() => toggleChannel(id, false)}
                        >
                          {tr("common.remove")}
                        </Button>
                      </div>
                    ))}
                    {available.map((ch) => (
                      <div
                        key={ch.id}
                        className="flex flex-col gap-1 py-1.5 sm:flex-row sm:items-center sm:justify-between sm:gap-3"
                      >
                        <label className="flex min-w-0 cursor-pointer items-center gap-2">
                          <Checkbox
                            checked={form.allowed_channel_ids.includes(ch.id)}
                            onCheckedChange={(checked) =>
                              toggleChannel(ch.id, checked === true)
                            }
                          />
                          <span className="break-all">{ch.name}</span>
                          {!ch.enabled && (
                            <span className="shrink-0 text-muted-foreground">
                              {tr("agents.disabled")}
                            </span>
                          )}
                        </label>
                        <ChannelID channel={ch} />
                      </div>
                    ))}
                    {!available.length && (
                      <p className="text-muted-foreground">
                        {tr("tokens.createAChannelFirst")}
                      </p>
                    )}
                  </div>
                  {directError && (
                    <p
                      role="alert"
                      className="text-rose-600 dark:text-rose-400"
                    >
                      {directError}
                    </p>
                  )}
                </fieldset>
                <div className="space-y-1.5">
                  <label className="flex cursor-pointer items-center gap-2">
                    <Checkbox
                      checked={form.scopes.includes(
                        "messages:send:routes-and-direct",
                      )}
                      onCheckedChange={() =>
                        toggleScope("messages:send:routes-and-direct")
                      }
                    />
                    {tr("tokens.allowRoutingAlongsideDirectDeliveryAdvanced")}
                  </label>
                  <p className="pl-6 text-muted-foreground">
                    {tr("tokens.forVSet")} <code>target_mode: "both"</code>
                    {tr("tokens.forVSet2")} <code>also_apply_routes: true</code>
                    {tr("tokens.forExampleNotifyAPhoneDirectly")}
                  </p>
                </div>
              </>
            )}
          </div>

          {/* Rate limit */}
          <div className="space-y-3 border-t border-border pt-4">
            <h3 className="text-xs font-semibold text-foreground">
              {tr("tokens.rateLimits")}
            </h3>
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1.5">
                <Label htmlFor="tok-rps">
                  {tr("tokens.requestsPerSecond")}
                </Label>
                <Input
                  id="tok-rps"
                  type="number"
                  min={0.1}
                  max={10000}
                  step={0.1}
                  required
                  className="tabular-nums"
                  value={form.rate_per_second}
                  onChange={(e) =>
                    setForm((p) => ({
                      ...p,
                      rate_per_second: Number(e.target.value),
                    }))
                  }
                />
                <p className="text-caption text-muted-foreground tabular-nums">
                  {form.rate_per_second > 0
                    ? tr("tokens.decimalsAllowedMeansOnceEverySeconds", {
                        value1: describeRatePerSecond(form.rate_per_second),
                      })
                    : tr("tokens.decimalsAllowedEGMeansOnce")}
                </p>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="tok-burst">{tr("tokens.burstCapacity")}</Label>
                <Input
                  id="tok-burst"
                  type="number"
                  min={1}
                  max={100000}
                  required
                  className="tabular-nums"
                  value={form.burst}
                  onChange={(e) =>
                    setForm((p) => ({ ...p, burst: Number(e.target.value) }))
                  }
                />
              </div>
            </div>
          </div>

          <ErrorAlert message={error} />

          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              onClick={onClose}
            >
              {tr("common.cancel")}
            </Button>
            <Button type="submit" disabled={busy || !canSubmit}>
              {busy && <Loader2 className="animate-spin" />}
              {busy
                ? tr("tokens.saving")
                : editing
                  ? tr("tokens.saveChanges")
                  : tr("tokens.createToken")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function TokenSecretDialog({
  secret,
  revealable = false,
  mode = "created",
  onClose,
}: {
  secret: string;
  revealable?: boolean;
  mode?: "created" | "rotated";
  onClose: () => void;
}) {
  useLocale();
  const [copied, setCopied] = React.useState(false);
  const [saved, setSaved] = React.useState(false);

  React.useEffect(() => {
    setCopied(false);
    setSaved(false);
  }, [secret]);

  const canClose = revealable || saved;

  const copySecret = async () => {
    await navigator.clipboard.writeText(secret);
    setCopied(true);
    toast.success(tr("tokens.tokenCopiedToClipboard"));
  };

  return (
    <Dialog
      open={Boolean(secret)}
      onOpenChange={(open) => {
        if (!open && canClose) onClose();
      }}
    >
      <DialogContent
        hideClose={!revealable}
        className="max-w-lg"
        onEscapeKeyDown={(e) => {
          if (!canClose) e.preventDefault();
        }}
        onPointerDownOutside={(e) => {
          if (!canClose) e.preventDefault();
        }}
      >
        <div className="flex items-start gap-3">
          <div className="flex size-10 shrink-0 items-center justify-center rounded-lg border border-border bg-muted text-foreground">
            <KeyRound className="size-4" />
          </div>
          <DialogHeader className="pr-0">
            <p className="text-caption font-medium text-emerald-600 dark:text-emerald-400">
              {mode === "rotated"
                ? tr("tokens.tokenRotated")
                : tr("tokens.tokenCreated")}
            </p>
            <DialogTitle>
              {revealable
                ? tr("tokens.apiTokenGeneratedAndStoredEncrypted")
                : tr("tokens.apiTokenShownOnce")}
            </DialogTitle>
            <DialogDescription>
              {revealable
                ? tr("tokens.storedUsingAKeyDerivedFrom")
                : tr("tokens.youCannotViewThisAgainAfter")}
            </DialogDescription>
          </DialogHeader>
        </div>

        <div className="mt-3 flex items-center gap-2 rounded-lg border border-border bg-zinc-950 p-3 text-zinc-100">
          <code className="min-w-0 flex-1 break-all font-mono text-xs">
            {secret}
          </code>
          <Button
            type="button"
            variant="secondary"
            size="sm"
            onClick={() => void copySecret()}
          >
            {copied ? (
              <Check className="size-3.5" />
            ) : (
              <Copy className="size-3.5" />
            )}
            {copied ? tr("tokens.copied") : tr("common.copy2")}
          </Button>
        </div>

        {!revealable && (
          <label className="mt-2 inline-flex cursor-pointer items-center gap-2 text-xs text-foreground">
            <Checkbox
              checked={saved}
              onCheckedChange={(c) => setSaved(c === true)}
            />
            {tr("tokens.iHaveStoredThisTokenSecurely")}
          </label>
        )}

        <DialogFooter>
          <Button disabled={!canClose} onClick={onClose}>
            {tr("common.close")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function formatDurationLabel(seconds: number) {
  if (seconds % 60 === 0) {
    return tr("tokens.min", { value1: seconds / 60 });
  }
  const mins = Math.floor(seconds / 60);
  const secs = seconds % 60;
  return mins > 0
    ? tr("tokens.minS", { value1: mins, value2: secs })
    : tr("channels.s2", { value1: secs });
}

export function TokenVaultUnlockDialog({
  open,
  targetName,
  ttlSeconds,
  vaultInitialized,
  busy,
  error,
  onClose,
  onSubmit,
}: {
  open: boolean;
  targetName?: string;
  ttlSeconds: number;
  vaultInitialized: boolean;
  busy: boolean;
  error: string;
  onClose: () => void;
  onSubmit: (password: string) => void;
}) {
  useLocale();
  const [password, setPassword] = React.useState("");

  React.useEffect(() => {
    if (open) setPassword("");
  }, [open]);

  const handleSubmit = (e: React.FormEvent) => {
    e.preventDefault();
    if (!password) return;
    onSubmit(password);
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy) onClose();
      }}
    >
      <DialogContent className="max-w-md">
        <div className="flex items-start gap-3">
          <div className="flex size-10 shrink-0 items-center justify-center rounded-lg border border-border bg-muted text-foreground">
            <Lock className="size-4" />
          </div>
          <DialogHeader className="pr-0">
            <p className="text-caption font-medium text-muted-foreground">
              {tr("tokens.tokenVault")}
            </p>
            <DialogTitle>
              {vaultInitialized
                ? tr("tokens.verifyAdministratorPassword")
                : tr("tokens.enableTokenVault")}
            </DialogTitle>
            <DialogDescription>
              {targetName
                ? tr("tokens.enterTheAdministratorPasswordToReveal", {
                    value1: targetName,
                    value2: formatDurationLabel(ttlSeconds),
                  })
                : vaultInitialized
                  ? tr("tokens.enterTheAdministratorPasswordToReveal2", {
                      value1: formatDurationLabel(ttlSeconds),
                    })
                  : tr("tokens.enterTheCurrentAdministratorPasswordTo")}
            </DialogDescription>
          </DialogHeader>
        </div>

        <form onSubmit={handleSubmit} className="mt-2 space-y-4">
          <ErrorAlert message={error} />
          <div className="space-y-1.5">
            <Label htmlFor="vault-unlock-password">
              {tr("common.administratorPassword")}
            </Label>
            <Input
              id="vault-unlock-password"
              type="password"
              autoComplete="current-password"
              autoFocus
              required
              disabled={busy}
              placeholder={tr("tokens.enterCurrentAdministratorPassword")}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </div>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              disabled={busy}
              onClick={onClose}
            >
              {tr("common.cancel")}
            </Button>
            <Button type="submit" disabled={busy || !password}>
              {busy && <Loader2 className="animate-spin" />}
              {busy
                ? tr("tokens.verifying")
                : vaultInitialized
                  ? tr("tokens.verifyAndUnlock")
                  : tr("tokens.enableAndUnlock")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
