import { tr } from "@/i18n";
import * as React from "react";
import { toast } from "sonner";
import { deliveryAPI, type Delivery } from "@/api/tokens-deliveries-digests";
import { useConfirm } from "@/contexts/confirm";
import { useCurrentView } from "@/hooks/use-current-view";
import { Button } from "@/components/ui/button";

export function useDeliveryActions(
  onSuccess: (replayId?: string) => Promise<void>,
  onError: () => Promise<void>,
) {
  const confirm = useConfirm();
  const isCurrent = useCurrentView();
  const [pending, setPending] = React.useState("");
  const busy = !!pending;
  const runAction = async (
    item: Delivery,
    action: "retry-now" | "replay" | "cancel",
  ) => {
    if (busy) return;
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
      if (!ok || !isCurrent()) return;
    }
    setPending(`${item.id}/${action}`);
    try {
      const result = await deliveryAPI.action(item.id, action);
      if (!isCurrent()) return;
      toast.success(
        action === "retry-now"
          ? tr("deliveries.immediateRetryRequested")
          : action === "replay"
            ? tr("deliveries.replayCreated")
            : tr("deliveries.deliveryCancelled"),
      );
      await onSuccess(result.delivery_id);
    } catch (reason) {
      if (!isCurrent()) return;
      toast.error(
        reason instanceof Error
          ? reason.message
          : tr("channels.operationFailed"),
      );
      await onError();
    } finally {
      setPending("");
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
            loading={pending === `${item.id}/retry-now`}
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
            loading={pending === `${item.id}/replay`}
            onClick={() => void runAction(item, "replay")}
          >
            {tr("deliveries.replay")}
          </Button>
        )}
        <Button
          variant="destructive-outline"
          size="sm"
          disabled={busy}
          loading={pending === `${item.id}/cancel`}
          onClick={() => void runAction(item, "cancel")}
        >
          {tr("common.cancel")}
        </Button>
      </div>
    );
  };

  return { busy, pending, setPending, deliveryActions };
}
