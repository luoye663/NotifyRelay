import { useLocale, tr } from "@/i18n";
import * as React from "react";
import { Eye, EyeOff } from "lucide-react";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

export interface SecretInputProps extends Omit<
  React.ComponentProps<"input">,
  "type" | "value" | "onChange"
> {
  value: string;
  onChange: (value: string) => void;
}

export function SecretInput({
  value,
  onChange,
  className,
  ...props
}: SecretInputProps) {
  useLocale();
  const [visible, setVisible] = React.useState(false);

  return (
    <div className="relative flex w-full items-center">
      <Input
        {...props}
        value={value}
        type={visible ? "text" : "password"}
        autoComplete="new-password"
        onChange={(event) => onChange(event.target.value)}
        className={cn("pr-9 font-mono text-xs", className)}
      />
      <button
        type="button"
        onClick={() => setVisible((prev) => !prev)}
        aria-label={visible ? tr("common.hideSecret") : tr("common.showSecret")}
        title={visible ? tr("common.hideSecret") : tr("common.showSecret")}
        className="absolute right-2 inline-flex size-6 cursor-pointer items-center justify-center rounded text-muted-foreground transition-colors hover:bg-accent hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring/40"
      >
        {visible ? (
          <EyeOff className="size-3.5" />
        ) : (
          <Eye className="size-3.5" />
        )}
      </button>
    </div>
  );
}
