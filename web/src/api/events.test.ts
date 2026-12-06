import { defineComponent, nextTick } from "vue";
import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useEventInvalidation } from "./events";

class FakeEventSource {
  static instances: FakeEventSource[] = [];
  onopen?: () => void;
  onerror?: () => void;
  closed = false;
  listeners = new Map<string, () => void>();
  readonly url: string;
  constructor(url: string) {
    this.url = url;
    FakeEventSource.instances.push(this);
  }
  addEventListener(type: string, listener: () => void) {
    this.listeners.set(type, listener);
  }
  close() {
    this.closed = true;
  }
}

let currentRefresh = () => Promise.resolve();
let currentOptions: {
  debounceMS?: number;
  random?: () => number;
  events?: readonly string[];
  refreshOnInitialOpen?: boolean;
} = {
  debounceMS: 150,
  random: () => 0.5,
};
const EventHost = defineComponent({
  setup() {
    return {
      connected: useEventInvalidation(currentRefresh, currentOptions),
    };
  },
  template: "<span>{{ connected }}</span>",
});

describe("useEventInvalidation", () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
    FakeEventSource.instances = [];
    currentOptions = { debounceMS: 150, random: () => 0.5 };
  });

  it("coalesces a burst and runs only one dirty follow-up", async () => {
    vi.useFakeTimers();
    vi.stubGlobal("EventSource", FakeEventSource);
    let finish: (() => void) | undefined;
    const refresh = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve;
        }),
    );
    currentRefresh = refresh;
    const wrapper = mount(EventHost);
    const source = FakeEventSource.instances[0]!;
    source.onopen?.();
    await nextTick();
    expect(refresh).toHaveBeenCalledTimes(1);
    for (let index = 0; index < 1000; index++)
      source.listeners.get("delivery.updated")?.();
    await vi.advanceTimersByTimeAsync(1000);
    expect(refresh).toHaveBeenCalledTimes(1);
    finish?.();
    await Promise.resolve();
    await Promise.resolve();
    expect(refresh).toHaveBeenCalledTimes(2);
    for (let index = 0; index < 1000; index++)
      source.listeners.get("queue.stats.updated")?.();
    finish?.();
    await vi.advanceTimersByTimeAsync(150);
    expect(refresh.mock.calls.length).toBeLessThanOrEqual(3);
    wrapper.unmount();
  });

  it("reconnects with backoff, refreshes on reopen, and stops after unmount", async () => {
    vi.useFakeTimers();
    vi.stubGlobal("EventSource", FakeEventSource);
    const refresh = vi.fn(async () => {});
    currentRefresh = refresh;
    const wrapper = mount(EventHost);
    const first = FakeEventSource.instances[0]!;
    first.onopen?.();
    await Promise.resolve();
    expect(refresh).toHaveBeenCalledTimes(1);
    first.onerror?.();
    expect(first.closed).toBe(true);
    await vi.advanceTimersByTimeAsync(500);
    const second = FakeEventSource.instances[1]!;
    expect(second).toBeDefined();
    second.onopen?.();
    await Promise.resolve();
    expect(refresh).toHaveBeenCalledTimes(2);
    second.listeners.get("delivery.updated")?.();
    wrapper.unmount();
    await vi.advanceTimersByTimeAsync(60000);
    expect(refresh).toHaveBeenCalledTimes(2);
    expect(FakeEventSource.instances).toHaveLength(2);
    expect(second.closed).toBe(true);
  });

  it("skips initial open refresh when refreshOnInitialOpen is false and filters events", async () => {
    vi.useFakeTimers();
    vi.stubGlobal("EventSource", FakeEventSource);
    const refresh = vi.fn(async () => {});
    currentRefresh = refresh;
    currentOptions = {
      debounceMS: 100,
      random: () => 0.5,
      events: ["delivery.updated"],
      refreshOnInitialOpen: false,
    };

    const wrapper = mount(EventHost);
    const first = FakeEventSource.instances[0]!;
    first.onopen?.();
    await Promise.resolve();
    expect(refresh).toHaveBeenCalledTimes(0);
    expect(first.listeners.has("delivery.updated")).toBe(true);
    expect(first.listeners.has("queue.stats.updated")).toBe(false);

    first.onerror?.();
    await vi.advanceTimersByTimeAsync(500);
    const second = FakeEventSource.instances[1]!;
    second.onopen?.();
    await Promise.resolve();
    expect(refresh).toHaveBeenCalledTimes(1);
    wrapper.unmount();
  });
});
