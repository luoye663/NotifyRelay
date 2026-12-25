import * as React from "react";
import {
  Ban,
  BookOpen,
  Check,
  Copy,
  Eye,
  EyeOff,
  KeyRound,
  Loader2,
  Lock,
  LockOpen,
  Pencil,
  Plus,
  RefreshCw,
  Search,
  ShieldAlert,
  Trash2,
} from "lucide-react";
import { toast } from "sonner";
import { APIError } from "@/api/client";
import { channelAPI, type Channel } from "@/api/channels";
import {
  scopeName,
  tokenAPI,
  type APIToken,
  type TokenInput,
} from "@/api/tokens-deliveries-digests";
import { useConfirm } from "@/contexts/confirm";
import {
  formatDate,
  formatRatePerSecond,
  shortRateInterval,
} from "@/lib/format";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  EmptyState,
  ErrorAlert,
  PageHeader,
} from "@/components/shared/page-header";
import { LifecycleBadge } from "@/components/shared/status-badge";
import { ApiGuide } from "@/pages/tokens/api-guide";
import { useTokenView } from "./use-token-view";
import {
  TokenFormDialog,
  TokenSecretDialog,
  TokenVaultUnlockDialog,
} from "@/pages/tokens/token-dialogs";

function formatCountdown(seconds: number) {
  const safe = Math.max(0, seconds);
  const mins = String(Math.floor(safe / 60)).padStart(2, "0");
  const secs = String(safe % 60).padStart(2, "0");
  return `${mins}:${secs}`;
}

type TokenStatus = "active" | "disabled" | "expired" | "revoked";

const REVOKED_DELETE_DELAY_MS = 24 * 60 * 60 * 1000;

const STATUS_LABELS: Record<TokenStatus, string> = {
  active: "使用中",
  disabled: "已停用",
  expired: "已过期",
  revoked: "已撤销",
};

function tokenStatus(item: APIToken): TokenStatus {
  if (item.revoked_at) return "revoked";
  if (item.expires_at && new Date(item.expires_at).getTime() <= Date.now()) {
    return "expired";
  }
  return item.enabled ? "active" : "disabled";
}

export function TokensPage() {
  const confirm = useConfirm();

  const [items, setItems] = React.useState<APIToken[]>([]);
  const [channels, setChannels] = React.useState<Channel[]>([]);
  const [activeTab, setActiveTab] = useTokenView("tab", ["tokens", "api"]);
  const [search, setSearch] = React.useState("");
  const [statusFilter, setStatusFilter] = React.useState<"" | TokenStatus>("");
  const [loading, setLoading] = React.useState(true);
  const [loadError, setLoadError] = React.useState("");
  const [busy, setBusy] = React.useState(false);

  const [formOpen, setFormOpen] = React.useState(false);
  const [editing, setEditing] = React.useState<APIToken | null>(null);
  const [formError, setFormError] = React.useState("");
  const [secretState, setSecretState] = React.useState<{
    value: string;
    revealable: boolean;
    mode: "created" | "rotated";
  } | null>(null);

  const [vaultInitialized, setVaultInitialized] = React.useState(true);
  const [revealTTLSeconds, setRevealTTLSeconds] = React.useState(120);
  const [vaultGrant, setVaultGrant] = React.useState<{
    token: string;
    expiresAtMs: number;
  } | null>(null);
  const [remainingSeconds, setRemainingSeconds] = React.useState(0);
  const [revealedTokens, setRevealedTokens] = React.useState<
    Record<string, string>
  >({});
  const [revealingId, setRevealingId] = React.useState<string | null>(null);
  const [copiedId, setCopiedId] = React.useState<string | null>(null);
  const [unlockOpen, setUnlockOpen] = React.useState(false);
  const [unlockBusy, setUnlockBusy] = React.useState(false);
  const [unlockError, setUnlockError] = React.useState("");
  const [pendingRevealToken, setPendingRevealToken] =
    React.useState<APIToken | null>(null);

  const grantTokenRef = React.useRef<string | null>(null);
  const loadControllerRef = React.useRef<AbortController | undefined>(
    undefined,
  );

  React.useEffect(() => {
    grantTokenRef.current = vaultGrant?.token ?? null;
  }, [vaultGrant]);

  React.useEffect(() => {
    return () => {
      const activeGrant = grantTokenRef.current;
      if (activeGrant) {
        void tokenAPI.lock(activeGrant).catch(() => {});
      }
    };
  }, []);

  React.useEffect(() => {
    if (!vaultGrant) {
      setRemainingSeconds(0);
      return;
    }
    const updateRemaining = () => {
      const left = Math.max(
        0,
        Math.ceil((vaultGrant.expiresAtMs - Date.now()) / 1000),
      );
      setRemainingSeconds(left);
      if (left <= 0) {
        setVaultGrant(null);
        setRevealedTokens({});
      }
    };
    updateRemaining();
    const timer = globalThis.setInterval(updateRemaining, 1000);
    return () => globalThis.clearInterval(timer);
  }, [vaultGrant]);

  const load = React.useCallback(async () => {
    loadControllerRef.current?.abort();
    const controller = new AbortController();
    loadControllerRef.current = controller;
    setLoading(true);
    try {
      const [tokensRes, channelItems] = await Promise.all([
        tokenAPI.list(controller.signal),
        channelAPI.list(controller.signal),
      ]);
      if (controller.signal.aborted) return;
      setItems(tokensRes.items);
      setVaultInitialized(tokensRes.vault_initialized);
      setRevealTTLSeconds(tokensRes.reveal_ttl_seconds);
      setChannels(channelItems);
      setLoadError("");
    } catch (reason) {
      if (controller.signal.aborted) return;
      setLoadError(
        reason instanceof Error ? reason.message : "无法加载访问令牌",
      );
    } finally {
      if (loadControllerRef.current === controller) {
        loadControllerRef.current = undefined;
        setLoading(false);
      }
    }
  }, []);

  const reloadTokens = React.useCallback(async () => {
    try {
      const tokensRes = await tokenAPI.list();
      setItems(tokensRes.items);
      setVaultInitialized(tokensRes.vault_initialized);
      setRevealTTLSeconds(tokensRes.reveal_ttl_seconds);
      setLoadError("");
    } catch (reason) {
      setLoadError(
        reason instanceof Error ? reason.message : "无法加载访问令牌",
      );
    }
  }, []);

  React.useEffect(() => {
    void load();
    return () => {
      loadControllerRef.current?.abort();
    };
  }, [load]);

  const counts = React.useMemo(
    () => ({
      total: items.length,
      active: items.filter((i) => tokenStatus(i) === "active").length,
      disabled: items.filter((i) => tokenStatus(i) === "disabled").length,
      unavailable: items.filter((i) =>
        ["expired", "revoked"].includes(tokenStatus(i)),
      ).length,
    }),
    [items],
  );

  const filteredItems = React.useMemo(() => {
    const query = search.trim().toLowerCase();
    return items.filter((item) => {
      if (statusFilter && tokenStatus(item) !== statusFilter) return false;
      if (!query) return true;
      return `${item.name} ${item.prefix}`.toLowerCase().includes(query);
    });
  }, [items, search, statusFilter]);

  const handleSave = async (input: TokenInput) => {
    setBusy(true);
    setFormError("");
    try {
      if (editing) {
        await tokenAPI.update(editing.id, input);
        toast.success(`已保存“${input.name}”的设置`);
      } else {
        const created = await tokenAPI.create(input);
        setSecretState({
          value: created.token,
          revealable: created.revealable,
          mode: "created",
        });
        toast.success(`已创建“${input.name}”`);
      }
      setFormOpen(false);
      setEditing(null);
      await reloadTokens();
    } catch (reason) {
      setFormError(reason instanceof Error ? reason.message : "保存令牌失败");
    } finally {
      setBusy(false);
    }
  };

  const revealWithGrant = async (item: APIToken, grantToken: string) => {
    setRevealingId(item.id);
    try {
      const revealed = await tokenAPI.reveal(item.id, grantToken);
      setRevealedTokens((prev) => ({ ...prev, [item.id]: revealed.token }));
    } catch (reason) {
      if (reason instanceof APIError && reason.code === "VAULT_LOCKED") {
        setVaultGrant(null);
        setRevealedTokens({});
        setPendingRevealToken(item);
        setUnlockError("");
        setUnlockOpen(true);
        toast.error("解锁已过期，请重新输入管理员密码");
        return;
      }
      toast.error(
        reason instanceof Error ? reason.message : "无法查看令牌密钥",
      );
    } finally {
      setRevealingId(null);
    }
  };

  const handleToggleReveal = (item: APIToken) => {
    if (revealedTokens[item.id]) {
      setRevealedTokens((prev) => {
        const next = { ...prev };
        delete next[item.id];
        return next;
      });
      return;
    }
    if (vaultGrant && vaultGrant.expiresAtMs > Date.now()) {
      void revealWithGrant(item, vaultGrant.token);
      return;
    }
    setVaultGrant(null);
    setRevealedTokens({});
    setPendingRevealToken(item);
    setUnlockError("");
    setUnlockOpen(true);
  };

  const handleUnlockSubmit = async (password: string) => {
    setUnlockBusy(true);
    setUnlockError("");
    try {
      const unlocked = await tokenAPI.unlock(password);
      const nextGrant = {
        token: unlocked.grant_token,
        expiresAtMs: Date.now() + unlocked.expires_in_seconds * 1000,
      };
      setVaultGrant(nextGrant);
      setVaultInitialized(true);
      setRevealTTLSeconds(unlocked.expires_in_seconds);
      setUnlockOpen(false);
      const target = pendingRevealToken;
      setPendingRevealToken(null);
      if (target) {
        await revealWithGrant(target, nextGrant.token);
      } else {
        toast.success("令牌查看已解锁");
      }
    } catch (reason) {
      setUnlockError(reason instanceof Error ? reason.message : "密码验证失败");
    } finally {
      setUnlockBusy(false);
    }
  };

  const handleLockVault = async () => {
    const activeGrant = vaultGrant?.token;
    setVaultGrant(null);
    setRevealedTokens({});
    if (activeGrant) {
      try {
        await tokenAPI.lock(activeGrant);
      } catch {
        // Local state is already cleared; server grant will expire naturally.
      }
    }
    toast.success("已锁定令牌查看");
  };

  const handleCopyRevealed = async (id: string, value: string) => {
    await navigator.clipboard.writeText(value);
    setCopiedId(id);
    toast.success("令牌已复制到剪贴板");
    globalThis.setTimeout(() => {
      setCopiedId((current) => (current === id ? null : current));
    }, 2000);
  };

  const handleRotate = async (item: APIToken) => {
    const ok = await confirm({
      title: "轮换访问令牌",
      description: `轮换“${item.name}”？旧令牌将立即失效。`,
      confirmText: "轮换令牌",
    });
    if (!ok) return;
    setBusy(true);
    try {
      const rotated = await tokenAPI.rotate(item.id);
      setRevealedTokens((prev) => {
        if (!prev[item.id]) return prev;
        const next = { ...prev };
        delete next[item.id];
        return next;
      });
      setSecretState({
        value: rotated.token,
        revealable: rotated.revealable,
        mode: "rotated",
      });
      toast.success(`已轮换“${item.name}”`);
      await reloadTokens();
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "轮换令牌失败");
    } finally {
      setBusy(false);
    }
  };

  const handleRevoke = async (item: APIToken) => {
    const ok = await confirm({
      title: "撤销访问令牌",
      description: `撤销“${item.name}”？此操作不可恢复。`,
      confirmText: "撤销令牌",
      destructive: true,
    });
    if (!ok) return;
    setBusy(true);
    try {
      await tokenAPI.revoke(item.id);
      setRevealedTokens((prev) => {
        if (!prev[item.id]) return prev;
        const next = { ...prev };
        delete next[item.id];
        return next;
      });
      toast.success(`已撤销“${item.name}”`);
      await reloadTokens();
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "撤销令牌失败");
    } finally {
      setBusy(false);
    }
  };

  const handleRemove = async (item: APIToken) => {
    if (!item.revoked_at) {
      toast.error("仅已撤销的令牌可以删除");
      return;
    }
    const availableAt =
      new Date(item.revoked_at).getTime() + REVOKED_DELETE_DELAY_MS;
    if (Date.now() < availableAt) {
      toast.error(
        `“${item.name}”需在撤销满 24 小时后才能删除（预计 ${formatDate(availableAt)} 后可删除）`,
      );
      return;
    }
    const ok = await confirm({
      title: "删除访问令牌",
      description: `永久删除已撤销的令牌“${item.name}”？此操作不可恢复。`,
      confirmText: "删除令牌",
      destructive: true,
    });
    if (!ok) return;
    setBusy(true);
    try {
      await tokenAPI.remove(item.id);
      toast.success(`已删除“${item.name}”`);
      await reloadTokens();
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "删除令牌失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <section className="space-y-6">
      <PageHeader
        title="访问令牌"
        description="管理外部调用凭据、权限范围，并在线调试消息接入 API。"
        actions={
          activeTab === "tokens" && (
            <Button
              onClick={() => {
                setEditing(null);
                setFormError("");
                setFormOpen(true);
              }}
            >
              <Plus />
              创建令牌
            </Button>
          )
        }
      />

      <Tabs value={activeTab} onValueChange={setActiveTab}>
        <TabsList>
          <TabsTrigger value="tokens">
            <KeyRound />
            访问令牌
          </TabsTrigger>
          <TabsTrigger value="api">
            <BookOpen />
            API 调用与调试
          </TabsTrigger>
        </TabsList>

        <TabsContent value="tokens" className="space-y-4">
          <div className="grid grid-cols-4 gap-1.5 sm:gap-3.5 nr-token-counts">
            {[
              {
                label: "全部令牌",
                val: counts.total,
                darkBorder: "dark:border-t-2 dark:border-t-blue-500/70",
                text: "text-foreground",
              },
              {
                label: "使用中",
                val: counts.active,
                darkBorder: "dark:border-t-2 dark:border-t-emerald-500/75",
                text: "text-emerald-600 dark:text-emerald-400",
              },
              {
                label: "已停用",
                val: counts.disabled,
                darkBorder: "dark:border-t-2 dark:border-t-amber-500/75",
                text: "text-amber-600 dark:text-amber-400",
              },
              {
                label: "过期或撤销",
                val: counts.unavailable,
                darkBorder: "dark:border-t-2 dark:border-t-rose-500/70",
                text: "text-red-600 dark:text-rose-400",
              },
            ].map((stat) => (
              <Card key={stat.label} className={stat.darkBorder}>
                <CardContent className="pt-4">
                  <p className="text-xs font-medium text-muted-foreground">
                    {stat.label}
                  </p>
                  <p
                    className={`mt-1.5 font-mono text-2xl font-semibold tabular-nums ${stat.text}`}
                  >
                    {stat.val}
                  </p>
                </CardContent>
              </Card>
            ))}
          </div>

          <div className="flex flex-wrap items-center gap-3 rounded-lg border border-border bg-card p-3">
            <div className="relative min-w-[220px] flex-1">
              <Search className="pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                value={search}
                placeholder="搜索名称或令牌前缀"
                className="pl-8"
                onChange={(e) => setSearch(e.target.value)}
              />
            </div>
            <div className="w-40">
              <NativeSelect
                aria-label="筛选令牌状态"
                value={statusFilter}
                onChange={(e) =>
                  setStatusFilter(e.target.value as "" | TokenStatus)
                }
              >
                <option value="">全部状态</option>
                <option value="active">使用中</option>
                <option value="disabled">已停用</option>
                <option value="expired">已过期</option>
                <option value="revoked">已撤销</option>
              </NativeSelect>
            </div>
            <span className="ml-auto text-xs text-muted-foreground tabular-nums">
              {filteredItems.length} 个令牌
            </span>
          </div>

          {!vaultInitialized && !loading && (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-amber-500/30 bg-amber-500/10 px-4 py-2.5 text-xs text-amber-800 dark:text-amber-300">
              <div className="flex items-center gap-2">
                <ShieldAlert className="size-4 shrink-0" />
                <span>
                  密钥保险箱尚未初始化：输入一次管理员密码启用后，新创建或轮换的令牌将支持加密保存与验证密码查看。
                </span>
              </div>
              <Button
                size="sm"
                variant="outline"
                onClick={() => {
                  setPendingRevealToken(null);
                  setUnlockError("");
                  setUnlockOpen(true);
                }}
              >
                <Lock className="size-3.5" />
                启用保险箱
              </Button>
            </div>
          )}

          {vaultGrant && remainingSeconds > 0 && (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-4 py-2.5 text-xs text-emerald-800 dark:text-emerald-300">
              <div className="flex items-center gap-2">
                <LockOpen className="size-4 shrink-0" />
                <span>
                  已解锁令牌查看 · 剩余{" "}
                  <span className="font-mono font-semibold tabular-nums">
                    {formatCountdown(remainingSeconds)}
                  </span>
                  （期间可连续点击查看多条密钥，到期或离开页面自动锁定）
                </span>
              </div>
              <Button
                size="sm"
                variant="outline"
                onClick={() => void handleLockVault()}
              >
                <Lock className="size-3.5" />
                立即锁定
              </Button>
            </div>
          )}

          <ErrorAlert
            message={loadError}
            action={
              <Button variant="outline" size="sm" onClick={() => void load()}>
                重新加载
              </Button>
            }
          />

          {loading ? (
            <div className="space-y-2.5">
              {Array.from({ length: 3 }).map((_, i) => (
                <Skeleton key={i} className="h-20 w-full rounded-lg" />
              ))}
            </div>
          ) : filteredItems.length === 0 ? (
            <EmptyState
              icon={<KeyRound className="size-4" />}
              title={
                items.length ? "没有符合筛选条件的令牌" : "尚未创建访问令牌"
              }
              description="创建 API Token 后即可通过 HTTP 接口向 NotifyRelay 推送消息。"
              action={
                !items.length && (
                  <Button
                    size="sm"
                    onClick={() => {
                      setEditing(null);
                      setFormError("");
                      setFormOpen(true);
                    }}
                  >
                    <Plus />
                    创建令牌
                  </Button>
                )
              }
            />
          ) : (
            <div className="nr-list">
              <table className="w-full text-left text-sm">
                <thead className="border-b border-border bg-muted/65 text-[11px] font-semibold tracking-wider text-muted-foreground uppercase">
                  <tr>
                    <th
                      data-cell="headline"
                      className="px-4 py-2.5 font-medium"
                    >
                      令牌
                    </th>
                    <th data-cell="scopes" className="px-4 py-2.5 font-medium">
                      权限与限流
                    </th>
                    <th data-cell="usage" className="px-4 py-2.5 font-medium">
                      使用情况
                    </th>
                    <th data-cell="state" className="px-4 py-2.5 font-medium">
                      状态
                    </th>
                    <th
                      data-cell="actions"
                      className="px-4 py-2.5 text-right font-medium"
                    >
                      操作
                    </th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {filteredItems.map((item) => {
                    const status = tokenStatus(item);
                    const lifecycle = status === "active" ? "enabled" : status;
                    const revealed = revealedTokens[item.id];
                    const canReveal = item.revealable && !item.revoked_at;
                    const isRevealing = revealingId === item.id;
                    return (
                      <tr
                        key={item.id}
                        className="transition-colors hover:bg-gray-50 dark:even:bg-muted/20 dark:hover:bg-blue-500/[0.045]"
                      >
                        <td data-cell="headline" className="px-4 py-3">
                          <div className="flex items-center gap-2">
                            <p className="font-medium text-foreground">
                              {item.name}
                            </p>
                            {!item.revealable && !item.revoked_at && (
                              <Badge variant="neutral">历史令牌</Badge>
                            )}
                          </div>
                          {revealed ? (
                            <div className="mt-1.5 flex max-w-md items-center gap-1.5 rounded-md border border-emerald-500/30 bg-muted/60 px-2 py-1">
                              <code className="min-w-0 flex-1 break-all font-mono text-xs text-foreground">
                                {revealed}
                              </code>
                              <Button
                                type="button"
                                variant="ghost"
                                size="icon-sm"
                                className="size-6 shrink-0"
                                title="复制令牌"
                                aria-label={`复制 ${item.name} 密钥`}
                                onClick={() =>
                                  void handleCopyRevealed(item.id, revealed)
                                }
                              >
                                {copiedId === item.id ? (
                                  <Check className="size-3.5 text-emerald-600 dark:text-emerald-400" />
                                ) : (
                                  <Copy className="size-3.5" />
                                )}
                              </Button>
                            </div>
                          ) : (
                            <p className="mt-0.5 font-mono text-xs text-muted-foreground">
                              <code>{item.prefix}…</code>
                            </p>
                          )}
                          <p className="mt-0.5 text-[11px] text-muted-foreground tabular-nums">
                            创建于{" "}
                            <span className="font-mono">
                              {formatDate(item.created_at)}
                            </span>
                          </p>
                        </td>
                        <td data-cell="scopes" className="px-4 py-3">
                          <div className="flex flex-wrap gap-1">
                            {item.scopes.map((s) => (
                              <Badge key={s} variant="neutral">
                                {scopeName(s)}
                                {s === "messages:send:direct" &&
                                  ` · ${item.allowed_channel_ids?.length ?? 0} 个通道`}
                              </Badge>
                            ))}
                          </div>
                          <p className="mt-1 text-[11px] text-muted-foreground tabular-nums">
                            <span className="font-mono">
                              {formatRatePerSecond(item.rate_per_second)}
                            </span>
                            {shortRateInterval(item.rate_per_second)
                              ? `（${shortRateInterval(item.rate_per_second)}）`
                              : ""}
                            {" · "}突发{" "}
                            <span className="font-mono">{item.burst}</span>
                          </p>
                        </td>
                        <td
                          data-cell="usage"
                          className="px-4 py-3 text-xs tabular-nums"
                        >
                          <p
                            className={
                              item.last_used_at
                                ? "font-mono text-foreground"
                                : "text-foreground"
                            }
                          >
                            {item.last_used_at
                              ? formatDate(item.last_used_at)
                              : "从未使用"}
                          </p>
                          <p className="mt-0.5 text-[11px] text-muted-foreground">
                            过期：
                            <span
                              className={
                                item.expires_at ? "font-mono" : undefined
                              }
                            >
                              {item.expires_at
                                ? formatDate(item.expires_at)
                                : "永不过期"}
                            </span>
                          </p>
                        </td>
                        <td data-cell="state" className="px-4 py-3">
                          <LifecycleBadge
                            state={lifecycle}
                            label={STATUS_LABELS[status]}
                          />
                        </td>
                        <td data-cell="actions" className="px-4 py-3">
                          <div className="flex items-center justify-end gap-1">
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              title={
                                revealed
                                  ? "隐藏密钥"
                                  : canReveal
                                    ? "查看密钥"
                                    : item.revoked_at
                                      ? "已撤销令牌不支持查看"
                                      : "历史令牌不支持查看，轮换后可查看"
                              }
                              aria-label={
                                revealed
                                  ? `隐藏 ${item.name} 密钥`
                                  : `查看 ${item.name} 密钥`
                              }
                              disabled={busy || isRevealing || !canReveal}
                              onClick={() => handleToggleReveal(item)}
                            >
                              {isRevealing ? (
                                <Loader2 className="animate-spin" />
                              ) : revealed ? (
                                <EyeOff />
                              ) : (
                                <Eye />
                              )}
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              title="编辑"
                              aria-label={`编辑 ${item.name}`}
                              disabled={busy || Boolean(item.revoked_at)}
                              onClick={() => {
                                setEditing(item);
                                setFormError("");
                                setFormOpen(true);
                              }}
                            >
                              <Pencil />
                            </Button>
                            <Button
                              variant="ghost"
                              size="icon-sm"
                              title="轮换令牌"
                              aria-label={`轮换 ${item.name}`}
                              disabled={busy || Boolean(item.revoked_at)}
                              onClick={() => void handleRotate(item)}
                            >
                              <RefreshCw />
                            </Button>
                            {!item.revoked_at ? (
                              <Button
                                variant="ghost"
                                size="icon-sm"
                                className="hover:text-rose-600 dark:hover:text-rose-400"
                                title="撤销令牌"
                                aria-label={`撤销 ${item.name}`}
                                disabled={busy}
                                onClick={() => void handleRevoke(item)}
                              >
                                <Ban />
                              </Button>
                            ) : (
                              <Button
                                variant="ghost"
                                size="icon-sm"
                                className="hover:text-rose-600 dark:hover:text-rose-400"
                                title="删除令牌（撤销满 24 小时后可删除）"
                                aria-label={`删除 ${item.name}`}
                                disabled={busy}
                                onClick={() => void handleRemove(item)}
                              >
                                <Trash2 />
                              </Button>
                            )}
                          </div>
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </TabsContent>

        <TabsContent value="api">
          <ApiGuide channels={channels} tokens={items} />
        </TabsContent>
      </Tabs>

      <TokenFormDialog
        open={formOpen}
        item={editing}
        channels={channels}
        busy={busy}
        error={formError}
        onClose={() => {
          setFormOpen(false);
          setEditing(null);
          setFormError("");
        }}
        onSubmit={(input) => void handleSave(input)}
      />

      <TokenSecretDialog
        secret={secretState?.value ?? ""}
        revealable={secretState?.revealable ?? false}
        mode={secretState?.mode ?? "created"}
        onClose={() => setSecretState(null)}
      />

      <TokenVaultUnlockDialog
        open={unlockOpen}
        targetName={pendingRevealToken?.name}
        ttlSeconds={revealTTLSeconds}
        vaultInitialized={vaultInitialized}
        busy={unlockBusy}
        error={unlockError}
        onClose={() => {
          setUnlockOpen(false);
          setPendingRevealToken(null);
          setUnlockError("");
        }}
        onSubmit={(password) => void handleUnlockSubmit(password)}
      />
    </section>
  );
}
