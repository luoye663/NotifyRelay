import * as React from "react";
import { Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ErrorAlert } from "@/components/shared/page-header";

export function SetupPage({
  busy,
  error,
  requiresToken,
  onSubmit,
}: {
  busy: boolean;
  error: string;
  requiresToken: boolean;
  onSubmit: (username: string, password: string, setupToken: string) => void;
}) {
  const [username, setUsername] = React.useState("");
  const [password, setPassword] = React.useState("");
  const [confirmation, setConfirmation] = React.useState("");
  const [setupToken, setSetupToken] = React.useState("");

  const mismatch = Boolean(confirmation && password !== confirmation);

  return (
    <form
      aria-busy={busy}
      className="space-y-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (password !== confirmation) return;
        onSubmit(username.trim(), password, setupToken);
      }}
    >
      <div className="space-y-1">
        <p className="font-mono text-[11px] font-medium tracking-wider text-muted-foreground uppercase">
          首次运行
        </p>
        <h2 className="text-lg font-semibold tracking-tight">
          初始化 NotifyRelay
        </h2>
        <p className="text-xs text-muted-foreground">创建首个管理员账户。</p>
      </div>

      <ErrorAlert message={error} />

      <div className="space-y-1.5">
        <Label htmlFor="setup-username">管理员用户名</Label>
        <Input
          id="setup-username"
          name="username"
          autoComplete="username"
          required
          maxLength={128}
          value={username}
          onChange={(e) => setUsername(e.target.value)}
        />
      </div>

      <div className="space-y-1.5">
        <Label htmlFor="setup-password">密码</Label>
        <Input
          id="setup-password"
          name="password"
          type="password"
          autoComplete="new-password"
          required
          minLength={12}
          maxLength={128}
          value={password}
          onChange={(e) => setPassword(e.target.value)}
        />
        <p className="text-[11px] text-muted-foreground">12 至 128 个字符</p>
      </div>

      <div className="space-y-1.5">
        <Label htmlFor="setup-confirm">确认密码</Label>
        <Input
          id="setup-confirm"
          name="confirmation"
          type="password"
          autoComplete="new-password"
          required
          minLength={12}
          maxLength={128}
          aria-invalid={mismatch}
          value={confirmation}
          onChange={(e) => setConfirmation(e.target.value)}
        />
        {mismatch && (
          <p className="text-xs text-rose-600 dark:text-rose-400">
            两次输入的密码不一致
          </p>
        )}
      </div>

      {requiresToken && (
        <div className="space-y-1.5">
          <Label htmlFor="setup-token">初始化令牌</Label>
          <Input
            id="setup-token"
            name="setup-token"
            type="password"
            autoComplete="off"
            required
            className="font-mono text-xs"
            value={setupToken}
            onChange={(e) => setSetupToken(e.target.value)}
          />
        </div>
      )}

      <Button
        type="submit"
        className="w-full"
        disabled={busy || password !== confirmation}
      >
        {busy && <Loader2 className="size-4 animate-spin" />}
        {busy ? "正在初始化..." : "创建管理员"}
      </Button>
    </form>
  );
}
