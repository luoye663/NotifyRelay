import { defineComponent, nextTick } from "vue";
import { mount } from "@vue/test-utils";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useEventInvalidation } from "./events";

class FakeEventSource {
  static latest: FakeEventSource;
  onopen?: () => void;
  onerror?: () => void;
  closed = false;
  listeners = new Map<string, () => void>();
  url: string;
  constructor(url: string) {
    this.url = url;
    FakeEventSource.latest = this;
  }
  addEventListener(type: string, listener: () => void) {
    this.listeners.set(type, listener);
  }
  close() {
    this.closed = true;
  }
}

let currentRefresh = () => {};
const EventHost = defineComponent({
  setup() {
    return { connected: useEventInvalidation(() => currentRefresh()) };
  },
  template: "<span>{{ connected }}</span>",
});

describe("useEventInvalidation", () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });
  it("refreshes after open and events, then closes on unmount", async () => {
    vi.stubGlobal("EventSource", FakeEventSource);
    const refresh = vi.fn();
    currentRefresh = refresh;
    const wrapper = mount(EventHost);
    expect(FakeEventSource.latest.url).toContain("/events");
    FakeEventSource.latest.onopen?.();
    await nextTick();
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(wrapper.text()).toBe("true");
    FakeEventSource.latest.listeners.get("delivery.updated")?.();
    expect(refresh).toHaveBeenCalledTimes(2);
    const source = FakeEventSource.latest;
    wrapper.unmount();
    expect(source.closed).toBe(true);
  });

  it("reconnects with backoff and fully refreshes after reopen", async () => {
    vi.useFakeTimers();
    vi.spyOn(Math, "random").mockReturnValue(0.5);
    vi.stubGlobal("EventSource", FakeEventSource);
    const refresh = vi.fn();
    currentRefresh = refresh;
    const wrapper = mount(EventHost);
    const first = FakeEventSource.latest;
    first.onopen?.();
    first.onerror?.();
    expect(first.closed).toBe(true);
    await vi.advanceTimersByTimeAsync(500);
    expect(FakeEventSource.latest).not.toBe(first);
    FakeEventSource.latest.onopen?.();
    expect(refresh).toHaveBeenCalledTimes(2);
    wrapper.unmount();
  });
});
