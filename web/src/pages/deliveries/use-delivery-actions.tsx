import { tr } from "@/i18n";
import * as React from "react";
import { toast } from "sonner";
import { deliveryAPI, type Delivery } from "@/api/tokens-deliveries-digests";
import { useConfirm } from "@/contexts/confirm";
import { Button } from "@/components/ui/button";

export function useDeliveryActions(
  onSuccess: (replayId?: string) => Promise<void>,
  onError: () => Promise<void>,
) {
  const confirm = useConfirm();
  const [busy, setBusy] = React.useState(false);
  const runAction = async (
    item: Delivery,
    action: "retry-now" | "replay" | "cancel",
  ) => {
    if (action === "cancel" || action === "replay") {
      const ok = await confirm({
        title:
          action === "cancel"
            ? tr("deliveries.cancelDelivery")
            : tr("deliveries.replayDelivery"),
        description:
          action === "cancel"
            ? tr("deliveries.cancelThisDeliveryResultsFromWorkers")
            : tr("deliveries.createANewReplayDelivery"),
        confirmText:
          action === "cancel"
            ? tr("deliveries.cancelDelivery")
            : tr("deliveries.createReplay"),
        destructive: action === "cancel",
      });
      if (!ok) return;
    }
    setBusy(true);
    try {
      const result = await deliveryAPI.action(item.id, action);
      toast.success(
        action === "retry-now"
          ? tr("deliveries.immediateRetryRequested")
          : action === "replay"
            ? tr("deliveries.replayCreated")
            : tr("deliveries.deliveryCancelled"),
      );
      await onSuccess(result.delivery_id);
    } catch (reason) {
      toast.error(
        reason instanceof Error
          ? reason.message
          : tr("channels.operationFailed"),
      );
      await onError();
    } finally {
      setBusy(false);
    }
  };

  const deliveryActions = (item: Delivery) => {
    if (!["pending", "processing", "retry", "dead"].includes(item.status))
      return null;
    return (
      <div className="inline-flex items-center gap-1.5 @max-[12rem]:flex-wrap">
        {item.status === "retry" && (
          <Button
            variant="outline"
            size="sm"
            disabled={busy}
            onClick={() => void runAction(item, "retry-now")}
          >
            {tr("deliveries.retryNow")}
          </Button>
        )}
        {item.status === "dead" && (
          <Button
            variant="outline"
            size="sm"
            disabled={busy}
            onClick={() => void runAction(item, "replay")}
          >
            {tr("deliveries.replay")}
          </Button>
        )}
        <Button
          variant="destructive-outline"
          size="sm"
          disabled={busy}
          onClick={() => void runAction(item, "cancel")}
        >
          {tr("common.cancel")}
        </Button>
      </div>
    );
  };

  return { busy, setBusy, deliveryActions };
}
