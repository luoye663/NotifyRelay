import { useState } from "react";

// 长期只记住界面偏好。令牌和调试草稿仍按标签页会话保存。
export function useTokenView<T extends string>(
  name: "tab" | "endpoint" | "version" | "fields",
  options: readonly T[],
) {
  const key = `notifyrelay.tokens.${name}`;
  const [value, setValue] = useState<T>(() => {
    try {
      const saved = window.localStorage.getItem(key);
      return options.find((option) => option === saved) ?? options[0];
    } catch {
      return options[0];
    }
  });

  function select(next: string) {
    const option = options.find((item) => item === next);
    if (!option) return;
    setValue(option);
    try {
      window.localStorage.setItem(key, option);
    } catch {
      // 禁用本地存储时，当前页面仍可切换。
    }
  }

  return [value, select] as const;
}
