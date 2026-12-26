import { clsx, type ClassValue } from "clsx";
import { extendTailwindMerge } from "tailwind-merge";

// 与 index.css 的自定义字号同步，避免合并类名时将它们当成文字颜色。
const twMerge = extendTailwindMerge({
  extend: { theme: { text: ["caption", "label", "section"] } },
});

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}
