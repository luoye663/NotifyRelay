import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { ErrorAlert } from "@/components/shared/page-header";
import type { ReactNode } from "react";

export function RouteDrawer({
  active,
  children,
  onClose,
  target,
  error,
}: {
  active: boolean;
  children: ReactNode;
  onClose: () => void;
  target?: number;
  error: string;
}) {
  if (!active) return <div className="space-y-4">{children}</div>;
  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent
        className="top-0 right-0 left-auto h-dvh max-h-dvh w-full max-w-2xl translate-x-0 translate-y-0 content-start gap-4 rounded-none bg-background"
        onOpenAutoFocus={(event) => {
          if (target === undefined) return;
          const field = document.getElementById(`route-channel-${target}`);
          if (field) {
            event.preventDefault();
            field.focus();
            field.scrollIntoView?.({ block: "center" });
          }
        }}
      >
        <DialogHeader>
          <DialogTitle>编辑编排草稿</DialogTitle>
          <DialogDescription>
            修改先保留在草稿中，整组保存后生效。
          </DialogDescription>
        </DialogHeader>
        {children}
        <ErrorAlert message={error} />
      </DialogContent>
    </Dialog>
  );
}
