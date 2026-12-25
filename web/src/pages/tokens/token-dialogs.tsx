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
    if (staleIDs.length) directError = "请移除已归档或不存在的通道";
    else if (!form.allowed_channel_ids.length)
      directError = "请至少选择一个允许直发的通道";
    else if (form.allowed_channel_ids.length > 500)
      directError = "最多允许 500 个直发通道";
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
          <p className="text-[11px] font-medium text-muted-foreground">
            访问控制
          </p>
          <DialogTitle>{editing ? "编辑访问令牌" : "创建访问令牌"}</DialogTitle>
          <DialogDescription>
            选择调用方可执行的操作，并设置投递方式和流量限制。
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={handleSubmit} className="mt-3 min-w-0 space-y-4">
          {/* Basic info */}
          <div className="space-y-3">
            <h3 className="text-xs font-semibold text-foreground">基本信息</h3>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1.5">
                <Label htmlFor="tok-name">名称 *</Label>
                <Input
                  id="tok-name"
                  required
                  maxLength={128}
                  placeholder="例如：生产环境部署通知"
                  value={form.name}
                  onChange={(e) =>
                    setForm((p) => ({ ...p, name: e.target.value }))
                  }
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="tok-exp">过期时间</Label>
                <Input
                  id="tok-exp"
                  type="datetime-local"
                  value={expiresLocal}
                  onChange={(e) => setExpiresLocal(e.target.value)}
                />
                <p className="text-[11px] text-muted-foreground">
                  留空表示永不过期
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
                    启用此令牌
                  </label>
                </div>
              )}
            </div>
          </div>

          {/* Scopes */}
          <div className="space-y-2.5 border-t border-border pt-4">
            <h3 className="text-xs font-semibold text-foreground">基础权限</h3>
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
                    <code className="block truncate text-[11px] text-muted-foreground">
                      {scope.value}
                    </code>
                    <span className="block text-[11px] text-muted-foreground">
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
                至少选择一个权限范围
              </p>
            )}
          </div>

          {/* Routing & direct send */}
          <div className="space-y-3 border-t border-border pt-4">
            <h3 className="text-xs font-semibold text-foreground">路由设置</h3>
            <p className="text-xs text-muted-foreground">
              未指定通道时，路由规则决定投递目标和模板。省略{" "}
              <code>route_key</code> 时使用下方默认值。
            </p>
            <div className="space-y-1.5">
              <Label htmlFor="tok-route-key">默认路由键</Label>
              <Input
                id="tok-route-key"
                aria-invalid={routeKeyTooLong}
                placeholder="例如：operations"
                className="font-mono text-xs"
                value={form.default_route_key}
                onChange={(e) =>
                  setForm((p) => ({ ...p, default_route_key: e.target.value }))
                }
              />
              {routeKeyTooLong && (
                <p role="alert" className="text-xs text-destructive">
                  默认路由键最多 256 个字符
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
              没有可投递目标时拒绝请求
            </label>
          </div>

          <div className="space-y-3 border-t border-border pt-4 text-xs">
            <h3 className="font-semibold">直接投递</h3>
            <label className="flex cursor-pointer items-center gap-2">
              <Checkbox
                checked={directEnabled}
                onCheckedChange={() => toggleScope("messages:send:direct")}
              />
              允许通过 channel_ids 指定通道
            </label>
            <p className="text-muted-foreground">
              开启后自动授予发送权限。指定通道时默认跳过路由，系统自动选择同类型的可用模板。
            </p>
            {directEnabled && (
              <>
                <fieldset className="min-w-0 space-y-2 rounded-lg border border-border p-3">
                  <legend className="px-1 font-medium">
                    允许直接投递的通道
                  </legend>
                  <p className="text-muted-foreground">
                    请复制 ID 填入 <code>channel_ids</code>
                    。此列表只限制调用方直接指定的通道。
                  </p>
                  <div className="max-h-52 divide-y divide-border overflow-y-auto">
                    {staleIDs.map((id) => (
                      <div
                        key={id}
                        className="flex items-center justify-between gap-2 py-1"
                      >
                        <span className="break-all text-muted-foreground">
                          {channels.find((ch) => ch.id === id)?.name ?? id}
                          （已归档或不存在）
                        </span>
                        <Button
                          type="button"
                          size="sm"
                          variant="ghost"
                          onClick={() => toggleChannel(id, false)}
                        >
                          移除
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
                              已停用
                            </span>
                          )}
                        </label>
                        <ChannelID channel={ch} />
                      </div>
                    ))}
                    {!available.length && (
                      <p className="text-muted-foreground">请先创建通知通道</p>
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
                    允许直发时同时匹配路由规则（高级）
                  </label>
                  <p className="pl-6 text-muted-foreground">
                    v2 请求设置 <code>target_mode: "both"</code>，v1 请求设置{" "}
                    <code>also_apply_routes: true</code>
                    。例如，直发到手机，同时根据路由通知值班群。路由目标可以在上方列表之外。
                  </p>
                </div>
              </>
            )}
          </div>

          {/* Rate limit */}
          <div className="space-y-3 border-t border-border pt-4">
            <h3 className="text-xs font-semibold text-foreground">流量限制</h3>
            <div className="grid grid-cols-2 gap-3">
              <div className="space-y-1.5">
                <Label htmlFor="tok-rps">请求速率（次/秒）</Label>
                <Input
                  id="tok-rps"
                  type="number"
                  min={0.1}
                  max={10000}
                  step={0.1}
                  required
                  className="font-mono tabular-nums"
                  value={form.rate_per_second}
                  onChange={(e) =>
                    setForm((p) => ({
                      ...p,
                      rate_per_second: Number(e.target.value),
                    }))
                  }
                />
                <p className="text-[11px] text-muted-foreground tabular-nums">
                  {form.rate_per_second > 0
                    ? `支持小数（如 0.5 表示每 2 秒 1 次）· 当前：${describeRatePerSecond(form.rate_per_second)}`
                    : "支持小数，例如 0.5 表示每 2 秒 1 次"}
                </p>
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="tok-burst">突发容量</Label>
                <Input
                  id="tok-burst"
                  type="number"
                  min={1}
                  max={100000}
                  required
                  className="font-mono tabular-nums"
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
              取消
            </Button>
            <Button type="submit" disabled={busy || !canSubmit}>
              {busy && <Loader2 className="animate-spin" />}
              {busy ? "正在保存..." : editing ? "保存更改" : "创建令牌"}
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
    toast.success("令牌已复制到剪贴板");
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
            <p className="text-[11px] font-medium text-emerald-600 dark:text-emerald-400">
              {mode === "rotated" ? "令牌已轮换" : "令牌已创建"}
            </p>
            <DialogTitle>
              {revealable ? "已生成并加密保存 API 令牌" : "API 令牌仅显示一次"}
            </DialogTitle>
            <DialogDescription>
              {revealable
                ? "此令牌已使用管理员密码派生密钥加密保存，后续可在访问令牌页验证密码后再次查看。"
                : "关闭后无法再次查看。请立即保存到密码管理器或安全的密钥存储中。"}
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
            {copied ? "已复制" : "复制"}
          </Button>
        </div>

        {!revealable && (
          <label className="mt-2 inline-flex cursor-pointer items-center gap-2 text-xs text-foreground">
            <Checkbox
              checked={saved}
              onCheckedChange={(c) => setSaved(c === true)}
            />
            我已安全保存此令牌
          </label>
        )}

        <DialogFooter>
          <Button disabled={!canClose} onClick={onClose}>
            关闭
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function formatDurationLabel(seconds: number) {
  if (seconds % 60 === 0) {
    return `${seconds / 60} 分钟`;
  }
  const mins = Math.floor(seconds / 60);
  const secs = seconds % 60;
  return mins > 0 ? `${mins} 分 ${secs} 秒` : `${secs} 秒`;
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
            <p className="text-[11px] font-medium text-muted-foreground">
              密钥保险箱
            </p>
            <DialogTitle>
              {vaultInitialized ? "验证管理员密码" : "启用令牌密钥保险箱"}
            </DialogTitle>
            <DialogDescription>
              {targetName
                ? `输入管理员密码以解锁并查看“${targetName}”。解锁后 ${formatDurationLabel(ttlSeconds)} 内可在当前页面连续查看多条令牌。`
                : vaultInitialized
                  ? `输入管理员密码以解锁令牌查看，${formatDurationLabel(ttlSeconds)} 内可连续查看多条令牌，并可随时手动锁定。`
                  : "输入当前管理员密码以初始化加密密钥对，之后新创建或轮换的令牌都将支持验证密码后查看。"}
            </DialogDescription>
          </DialogHeader>
        </div>

        <form onSubmit={handleSubmit} className="mt-2 space-y-4">
          <ErrorAlert message={error} />
          <div className="space-y-1.5">
            <Label htmlFor="vault-unlock-password">管理员密码</Label>
            <Input
              id="vault-unlock-password"
              type="password"
              autoComplete="current-password"
              autoFocus
              required
              disabled={busy}
              placeholder="请输入当前管理员密码"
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
              取消
            </Button>
            <Button type="submit" disabled={busy || !password}>
              {busy && <Loader2 className="animate-spin" />}
              {busy
                ? "验证中..."
                : vaultInitialized
                  ? "验证并解锁"
                  : "启用并解锁"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
