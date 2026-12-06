import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  dashboard: vi.fn(),
  runtimeDashboard: vi.fn(),
}));

vi.mock("../../api/management", () => ({
  managementAPI: mocks,
}));
vi.mock("../../api/events", async () => {
  const { ref } = await import("vue");
  return { useEventInvalidation: () => ref(true) };
});

import DashboardPage from "./DashboardPage.vue";

describe("DashboardPage", () => {
  beforeEach(() => {
    mocks.dashboard.mockReset().mockResolvedValue({
      ingest: { "1h": 2, "24h": 8 },
      deliveries: {},
      pending: 0,
      channels: [],
      database_bytes: 1024,
      wal_bytes: 0,
      disk_free_bytes: 2048,
      storage_protected: false,
      warnings: [],
    });
    mocks.runtimeDashboard.mockReset().mockResolvedValue({
      current: {
        sampled_at: "2026-08-03T12:00:00Z",
        memory_rss_bytes: 64 * 1024 * 1024,
        memory_heap_bytes: 32 * 1024 * 1024,
        cpu_percent: 12.5,
        gc_cycles: 1,
        gc_pause_ns: 1_200_000,
      },
      samples: [],
      sample_interval_seconds: 15,
      retention_hours: 168,
    });
  });

  it("renders runtime metrics and reloads the selected range", async () => {
    const wrapper = mount(DashboardPage, {
      global: {
        stubs: {
          DigestDashboard: true,
          RuntimeHistoryChart: true,
        },
      },
    });
    await flushPromises();

    expect(wrapper.text()).toContain("12.5%");
    expect(wrapper.text()).toContain("64.0 MiB");
    expect(wrapper.text()).toContain("Go 堆 32.0 MiB");
    expect(mocks.runtimeDashboard).toHaveBeenCalledWith(
      "1h",
      expect.any(globalThis.AbortSignal),
    );

    await wrapper.findAll(".range-control button")[1]!.trigger("click");
    await flushPromises();
    expect(mocks.runtimeDashboard).toHaveBeenLastCalledWith(
      "6h",
      expect.any(globalThis.AbortSignal),
    );
    wrapper.unmount();
  });
});
