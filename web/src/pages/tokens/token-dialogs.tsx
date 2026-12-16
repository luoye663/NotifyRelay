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
  const canSubmit = form.name.trim().length > 0 && form.scopes.length > 0;
  const directEnabled = form.scopes.includes("messages:send:direct");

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
            配置令牌权限范围、默认路由键及流量限制。
          </DialogDescription>
        </DialogHeader>

        <form onSubmit={handleSubmit} className="mt-2 space-y-5">
          {/* Basic info */}
          <div className="space-y-3">
            <h3 className="text-xs font-semibold text-foreground">基本信息</h3>
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
              <div className="space-y-1.5 sm:col-span-2">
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
                <div className="flex items-center pt-5">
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
            <h3 className="text-xs font-semibold text-foreground">权限范围</h3>
            <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
              {TOKEN_SCOPES.map((scope) => (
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
            <h3 className="text-xs font-semibold text-foreground">
              路由与直接投递
            </h3>
            <div className="space-y-1.5">
              <Label htmlFor="tok-route-key">默认路由键</Label>
              <Input
                id="tok-route-key"
                maxLength={256}
                placeholder="例如：operations"
                className="font-mono text-xs"
                value={form.default_route_key}
                onChange={(e) =>
                  setForm((p) => ({ ...p, default_route_key: e.target.value }))
                }
              />
            </div>
            <label className="inline-flex cursor-pointer items-center gap-2 text-xs">
              <Checkbox
                checked={form.reject_if_no_route}
                onCheckedChange={(c) =>
                  setForm((p) => ({ ...p, reject_if_no_route: c === true }))
                }
              />
              无匹配路由时拒绝请求
            </label>

            <fieldset
              disabled={!directEnabled}
              className="space-y-2 rounded-lg border border-border bg-muted/20 p-3 disabled:opacity-50"
            >
              <legend className="px-1 text-xs font-medium text-foreground">
                直接投递通道允许列表
              </legend>
              <p className="text-[11px] text-muted-foreground">
                仅被选中的通道可通过 channel_ids 直接投递。
              </p>
              {channels.length > 0 ? (
                <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                  {channels.map((ch) => (
                    <label
                      key={ch.id}
                      className="inline-flex cursor-pointer items-center gap-2 text-xs"
                    >
                      <Checkbox
                        disabled={!directEnabled}
                        checked={form.allowed_channel_ids.includes(ch.id)}
                        onCheckedChange={(checked) =>
                          setForm((p) => ({
                            ...p,
                            allowed_channel_ids:
                              checked === true
                                ? [
                                    ...new Set([
                                      ...p.allowed_channel_ids,
                                      ch.id,
                                    ]),
                                  ]
                                : p.allowed_channel_ids.filter(
                                    (id) => id !== ch.id,
                                  ),
                          }))
                        }
                      />
                      <span className="truncate">{ch.name}</span>
                    </label>
                  ))}
                </div>
              ) : (
                <p className="text-xs text-muted-foreground">
                  当前没有可用通知通道
                </p>
              )}
            </fieldset>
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
