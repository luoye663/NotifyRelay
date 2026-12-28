import { expect, it } from "vitest";
import {
  channelWidth,
  nodeHeight,
  ruleWidth,
  type Positions,
} from "./route-layout";
import { placementInView, revealNode } from "./route-viewport";

const view = { x: 420, y: -350, width: 760, height: 640, zoom: 1.5 };

it("平移缩放后按当前视野左右分列，连续添加不覆盖已有节点", () => {
  const positions: Positions = { far: { x: 8000, y: 9000 } };
  const rule = placementInView(view, positions, "rule");
  positions.rule = rule;
  const first = placementInView(view, positions, "channel:1");
  positions["channel:1"] = first;
  const second = placementInView(view, positions, "channel:2");
  expect(rule.x + ruleWidth).toBeLessThan(first.x);
  expect(first.x).toBe(second.x);
  expect(Math.abs(first.y - second.y)).toBeGreaterThanOrEqual(nodeHeight);
  for (const [point, width] of [
    [rule, ruleWidth],
    [first, channelWidth],
    [second, channelWidth],
  ] as const) {
    expect(view.x + point.x * view.zoom).toBeGreaterThanOrEqual(16);
    expect(view.x + (point.x + width) * view.zoom).toBeLessThanOrEqual(
      view.width - 16,
    );
    expect(view.y + point.y * view.zoom).toBeGreaterThanOrEqual(60);
    expect(view.y + (point.y + nodeHeight) * view.zoom).toBeLessThanOrEqual(
      view.height - 60,
    );
  }
});

it("复制节点优先就近避让，原列没有空间时寻找相邻空位", () => {
  const short = { ...view, height: 280 };
  const source = placementInView(short, {}, "channel:1");
  const copy = placementInView(
    short,
    { "channel:1": source },
    "channel:2",
    source,
  );
  expect(copy.x + channelWidth).toBeLessThan(source.x);
  expect(copy.y).toBe(source.y);
});

it("视野已满时错位叠放，极窄视窗仍能看到节点中心", () => {
  const small = { x: 0, y: 0, width: 280, height: 270, zoom: 1 };
  const first = placementInView(small, {}, "channel:1");
  const next = placementInView(small, { "channel:1": first }, "channel:2");
  expect(next).not.toEqual(first);
  expect(next.x + channelWidth).toBeLessThanOrEqual(small.width);
  expect(next.y + nodeHeight).toBeLessThanOrEqual(small.height);
  const large = placementInView({ ...small, zoom: 2 }, {}, "rule");
  expect((large.x + ruleWidth / 2) * 2).toBe(small.width / 2);
});

it("主动定位只平移不可见的方向，保留另一个方向和缩放比例", () => {
  const point = { x: 20, y: 350 };
  expect(revealNode(view, "channel:1", point)).toBeUndefined();
  const clipped = revealNode(view, "rule", point)!;
  expect(clipped.zoom).toBe(view.zoom);
  expect(clipped.y).toBe(view.y);
  expect(clipped.x + (point.x + ruleWidth / 2) * clipped.zoom).toBe(
    view.width / 2,
  );
  const far = revealNode(view, "channel:1", { ...point, y: 3000 })!;
  expect(far.x).toBe(view.x);
  expect(far.y + (3000 + nodeHeight / 2) * far.zoom).toBe(view.height / 2);
});
