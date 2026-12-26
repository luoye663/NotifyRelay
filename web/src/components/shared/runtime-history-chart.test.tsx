import { afterEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen } from "@testing-library/react";
import type { RuntimeMetricSample } from "@/api/management";
import { RuntimeHistoryChart } from "./runtime-history-chart";

function makeSamples(): RuntimeMetricSample[] {
  const base = new Date("2026-12-16T08:00:00.000Z").getTime();
  return [
    {
      sampled_at: new Date(base).toISOString(),
      memory_rss_bytes: 32 * 1024 * 1024,
      memory_heap_bytes: 8 * 1024 * 1024,
      cpu_percent: 1.2,
      gc_cycles: 1,
      gc_pause_ns: 200_000,
    },
    {
      sampled_at: new Date(base + 30 * 60 * 1000).toISOString(),
      memory_rss_bytes: 48 * 1024 * 1024,
      memory_heap_bytes: 16 * 1024 * 1024,
      cpu_percent: 2.5,
      gc_cycles: 2,
      gc_pause_ns: 1_500_000,
    },
    {
      sampled_at: new Date(base + 60 * 60 * 1000).toISOString(),
      memory_rss_bytes: 96 * 1024 * 1024,
      memory_heap_bytes: 64 * 1024 * 1024,
      cpu_percent: 5.0,
      gc_cycles: 3,
      gc_pause_ns: 4_200_000,
    },
  ];
}

describe("RuntimeHistoryChart", () => {
  const originalResizeObserver = globalThis.ResizeObserver;

  afterEach(() => {
    globalThis.ResizeObserver = originalResizeObserver;
    vi.restoreAllMocks();
  });

  it("adapts SVG viewBox width to container size after data loads and on resize", () => {
    let observerCallback: ResizeObserverCallback | null = null;
    globalThis.ResizeObserver = class MockResizeObserver {
      constructor(cb: ResizeObserverCallback) {
        observerCallback = cb;
      }
      observe() {}
      unobserve() {}
      disconnect() {}
    };

    const rectSpy = vi
      .spyOn(HTMLElement.prototype, "getBoundingClientRect")
      .mockReturnValue({
        x: 0,
        y: 0,
        top: 0,
        left: 0,
        bottom: 250,
        right: 1120,
        width: 1120,
        height: 250,
        toJSON: () => ({}),
      });

    const { rerender } = render(<RuntimeHistoryChart samples={[]} />);
    expect(screen.getByText("暂无运行采样数据")).toBeInTheDocument();

    rerender(<RuntimeHistoryChart samples={makeSamples()} />);
    const svg = screen.getByRole("img", {
      name: "内存占用和 GC 暂停时间折线图",
    });
    expect(svg).toHaveAttribute("viewBox", "0 0 1120 250");
    const times = () =>
      Array.from(
        svg.querySelectorAll(":scope > text"),
        (node) => node.textContent,
      );
    const wideTimes = times();
    expect(wideTimes).toHaveLength(3);

    act(() => {
      observerCallback?.(
        [
          {
            contentRect: { width: 640, height: 250 } as DOMRectReadOnly,
          } as ResizeObserverEntry,
        ],
        {} as ResizeObserver,
      );
    });

    expect(svg).toHaveAttribute("viewBox", "0 0 640 250");
    act(() => {
      observerCallback?.(
        [{ contentRect: { width: 160 } } as ResizeObserverEntry],
        {} as ResizeObserver,
      );
    });
    expect(times()).toEqual([wideTimes[0], wideTimes[2]]);
    rectSpy.mockRestore();
  });

  it("tracks hover accurately across the full width and accounts for SVG aspect letterboxing", () => {
    const samples = makeSamples();
    render(<RuntimeHistoryChart samples={samples} />);

    const svg = screen.getByRole("img", {
      name: "内存占用和 GC 暂停时间折线图",
    });
    // Default fallback viewBox is 820x250 in jsdom; simulate a wider 1220x250 SVG rect
    // so the 820x250 viewBox is horizontally letterboxed with 200px offset on each side.
    vi.spyOn(svg, "getBoundingClientRect").mockReturnValue({
      x: 100,
      y: 0,
      top: 0,
      left: 100,
      bottom: 250,
      right: 1320,
      width: 1220,
      height: 250,
      toJSON: () => ({}),
    });

    // viewBox left edge is at clientX = 100 + 200 = 300; pad.left is 36 -> plot starts at 336
    fireEvent.mouseMove(svg, { clientX: 336, clientY: 120 });
    expect(screen.getByText("32.00 MiB")).toBeInTheDocument();

    // plot midpoint is at svgX = 410 -> clientX = 300 + 410 = 710
    fireEvent.mouseMove(svg, { clientX: 710, clientY: 120 });
    expect(screen.getByText("48.00 MiB")).toBeInTheDocument();

    // plot right edge is at svgX = 820 - 36 = 784 -> clientX = 300 + 784 = 1084
    fireEvent.mouseMove(svg, { clientX: 1084, clientY: 120 });
    expect(screen.getByText("96.00 MiB")).toBeInTheDocument();

    fireEvent.mouseLeave(svg);
    expect(screen.queryByText("96.00 MiB")).not.toBeInTheDocument();
  });
});
