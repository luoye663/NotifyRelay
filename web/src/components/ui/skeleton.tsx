import * as React from "react";
import { cn } from "@/lib/utils";

function Skeleton({
  className,
  ...props
}: React.HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn(
        "nr-skeleton rounded-md bg-zinc-200/75 dark:bg-zinc-800/75",
        className,
      )}
      {...props}
    />
  );
}

export { Skeleton };
