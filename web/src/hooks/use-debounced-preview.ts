import * as React from "react";
import { tr } from "@/i18n";

export function useDebouncedPreview<T>(
  request: ((signal: AbortSignal) => Promise<T>) | null,
  delay: number,
) {
  const [preview, setPreview] = React.useState<T | null>(null);
  const [previewError, setPreviewError] = React.useState("");
  const [previewLoading, setPreviewLoading] = React.useState(false);
  const [revision, refresh] = React.useReducer((v) => v + 1, 0);
  const lastRevision = React.useRef(revision);

  // 输入一旦变化，旧预览就不再有效。只延迟发送下一次请求，手动刷新直接发送。
  React.useLayoutEffect(() => {
    setPreview(null);
    setPreviewError("");
    setPreviewLoading(!!request);
    if (!request) return;
    const controller = new AbortController();
    const { signal } = controller;
    const timer = window.setTimeout(
      async () => {
        try {
          const result = await request(signal);
          if (!signal.aborted) setPreview(result);
        } catch (reason) {
          if (!signal.aborted)
            setPreviewError(
              reason instanceof Error
                ? reason.message
                : tr("routes.previewFailed"),
            );
        } finally {
          if (!signal.aborted) setPreviewLoading(false);
        }
      },
      revision === lastRevision.current ? delay : 0,
    );
    lastRevision.current = revision;
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [request, delay, revision]);

  return { preview, previewError, setPreviewError, previewLoading, refresh };
}
