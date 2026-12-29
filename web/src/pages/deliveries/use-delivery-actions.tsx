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
        title: action === "cancel" ? "取消投递" : "重放投递",
        description:
          action === "cancel"
            ? "确认取消此投递？处理中任务的旧 Worker 结果将被忽略。"
            : "确认创建一个新的重放投递？",
        confirmText: action === "cancel" ? "取消投递" : "创建重放",
        destructive: action === "cancel",
      });
      if (!ok) return;
    }
    setBusy(true);
    try {
      const result = await deliveryAPI.action(item.id, action);
      toast.success(
        action === "retry-now"
          ? "已触发立即重试"
          : action === "replay"
            ? "已创建重放投递"
            : "已取消投递",
      );
      await onSuccess(result.delivery_id);
    } catch (reason) {
      toast.error(reason instanceof Error ? reason.message : "操作失败");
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
            立即重试
          </Button>
        )}
        {item.status === "dead" && (
          <Button
            variant="outline"
            size="sm"
            disabled={busy}
            onClick={() => void runAction(item, "replay")}
          >
            重放
          </Button>
        )}
        <Button
          variant="destructive-outline"
          size="sm"
          disabled={busy}
          onClick={() => void runAction(item, "cancel")}
        >
          取消
        </Button>
      </div>
    );
  };

  return { busy, setBusy, deliveryActions };
}
