import type { CanvasPoint } from "@/api/routes";
import {
  channelWidth,
  isChannel,
  nodeHeight,
  ruleWidth,
  type Positions,
} from "./route-layout";

type View = CanvasPoint & { width: number; height: number; zoom: number };
const widthOf = (id: string) => (isChannel(id) ? channelWidth : ruleWidth);
const clamp = (n: number, min: number, max: number) =>
  Math.max(min, Math.min(max, n));

// 主动定位只平移被裁切的轴。已经可见的节点保持原位，不改变用户的缩放比例。
export function revealNode(view: View, id: string, point: CanvasPoint) {
  function offset(origin: number, size: number, start: number, length: number) {
    const pos = origin + start * view.zoom;
    const span = length * view.zoom;
    if (pos >= 0 && pos + span <= size) return origin;
    return (size - span) / 2 - start * view.zoom;
  }
  const x = offset(view.x, view.width, point.x, widthOf(id));
  const y = offset(view.y, view.height, point.y, nodeHeight);
  if (x !== view.x || y !== view.y) return { x, y, zoom: view.zoom };
}

export function placementInView(
  view: View,
  positions: Positions,
  id: string,
  preferred?: CanvasPoint,
): CanvasPoint {
  const { zoom } = view;
  const width = widthOf(id);
  // 将画布内的像素范围反算为节点左上角可用的坐标，给工具栏留出空间。
  // 大倍率下若卡片本身超过视窗，沿该方向居中，尽量展示卡片内容。
  function range(
    origin: number,
    size: number,
    length: number,
    padding: number,
  ) {
    const space = size - length * zoom;
    const margin = Math.min(padding, space / 2);
    return [(margin - origin) / zoom, (space - margin - origin) / zoom];
  }
  const [left, right] = range(view.x, view.width, width, 16);
  const [top, bottom] = range(view.y, view.height, nodeHeight, 60);
  const center = isChannel(id) ? 0.75 : 0.25;
  const x0 = clamp(
    preferred?.x ?? (view.width * center - view.x) / zoom - width / 2,
    left,
    right,
  );
  const y0 = clamp(preferred?.y ?? (top + bottom) / 2, top, bottom);
  const others = Object.entries(positions).filter(([key]) => key !== id);

  function nearest(stagger: boolean) {
    // 每个已有节点对应一块新节点左上角不能落入的区域。只需检查首选列和
    // 各区域的左右边界，在每列按纵坐标合并遮挡区间，找到最近的空位。
    const gap = 12;
    const step = 24 / zoom;
    const blocked = others
      .map(([key, p]) => ({
        l: p.x - (stagger ? step : width + gap),
        r: p.x + (stagger ? step : widthOf(key) + gap),
        t: p.y - (stagger ? step : nodeHeight + gap),
        b: p.y + (stagger ? step : nodeHeight + gap),
      }))
      .filter((b) => b.r > left && b.l < right && b.b > top && b.t < bottom)
      .sort((a, b) => a.t - b.t);
    const columns = new Set([x0, ...blocked.flatMap((b) => [b.l, b.r])]);
    let best: CanvasPoint | undefined;
    let distance = Infinity;
    for (const x of columns) {
      if (x < left || x > right || (x - x0) ** 2 >= distance) continue;
      let start = top;
      function consider(end: number) {
        if (start > end) return;
        const y = clamp(y0, start, end);
        const d = (x - x0) ** 2 + (y - y0) ** 2;
        if (d < distance) {
          distance = d;
          best = { x, y };
        }
      }
      for (const b of blocked) {
        if (x <= b.l || x >= b.r) continue;
        consider(b.t);
        start = Math.max(start, b.b);
        if (start > bottom) break;
      }
      consider(bottom);
    }
    return best;
  }

  // 视窗已满时允许卡片错位叠放，仍然保留用户当前的视野。
  return nearest(false) ?? nearest(true) ?? { x: x0, y: y0 };
}
