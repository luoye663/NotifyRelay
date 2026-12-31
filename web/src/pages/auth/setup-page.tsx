import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { Loader2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { ErrorAlert } from "@/components/shared/page-header";

export function SetupPage({
  siteTitle,
  busy,
  error,
  requiresToken,
  onSubmit,
}: {
  siteTitle: string;
  busy: boolean;
  error: string;
  requiresToken: boolean;
  onSubmit: (username: string, password: string, setupToken: string) => void;
}) {
  useLocale();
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
        <p className="text-caption font-medium text-muted-foreground">
          {tr("auth.firstRun")}
        </p>
        <h2 className="text-lg font-semibold wrap-anywhere">
          {tr("auth.setUpSite", { title: siteTitle })}
        </h2>
        <p className="text-xs text-muted-foreground">
          {tr("auth.createYourFirstAdministratorAccount")}
        </p>
      </div>

      <ErrorAlert message={error} />

      <div className="space-y-1.5">
        <Label htmlFor="setup-username">
          {tr("auth.administratorUsername")}
        </Label>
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
        <Label htmlFor="setup-password">{tr("auth.password")}</Label>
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
        <p className="text-caption text-muted-foreground">
          {tr("auth.toCharacters")}
        </p>
      </div>

      <div className="space-y-1.5">
        <Label htmlFor="setup-confirm">{tr("auth.confirmPassword")}</Label>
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
            {tr("auth.passwordsDoNotMatch")}
          </p>
        )}
      </div>

      {requiresToken && (
        <div className="space-y-1.5">
          <Label htmlFor="setup-token">{tr("auth.setupToken")}</Label>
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
        {busy ? tr("auth.settingUp") : tr("auth.createAdministrator")}
      </Button>
    </form>
  );
}
