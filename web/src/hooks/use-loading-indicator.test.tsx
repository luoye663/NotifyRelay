import { afterEach, describe, expect, it, vi } from "vitest";
import { act, render, screen } from "@testing-library/react";
import { apiRequest, getPendingRequestCount } from "@/api/client";
import { useLoadingIndicator } from "./use-loading-indicator";

function Probe() {
  const { pendingCount, barState, statusPhase } = useLoadingIndicator();
  return (
    <div>
      <span data-testid="count">{pendingCount}</span>
      <span data-testid="bar">{barState}</span>
      <span data-testid="status">{statusPhase}</span>
    </div>
  );
}

describe("useLoadingIndicator and apiRequest tracking", () => {
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it("does not flicker bar for fast requests", async () => {
    vi.useFakeTimers();
    let resolveFetch!: (res: Response) => void;
    vi.spyOn(globalThis, "fetch").mockImplementation(
      () =>
        new Promise<Response>((resolve) => {
          resolveFetch = resolve;
        }),
    );

    render(<Probe />);
    let pending!: Promise<unknown>;
    act(() => {
      pending = apiRequest("/channels");
    });

    expect(screen.getByTestId("count").textContent).toBe("1");
    act(() => {
      vi.advanceTimersByTime(80);
    });
    expect(screen.getByTestId("bar").textContent).toBe("idle");
    expect(screen.getByTestId("status").textContent).toBe("idle");

    await act(async () => {
      resolveFetch(
        new Response(
          JSON.stringify({ data: { items: [] }, request_id: "r1" }),
          {
            status: 200,
          },
        ),
      );
      await pending;
    });

    expect(screen.getByTestId("count").textContent).toBe("0");
    expect(screen.getByTestId("bar").textContent).toBe("idle");
  });

  it("transitions through active, loading, slow, finishing, and idle on slow requests", async () => {
    vi.useFakeTimers();
    let resolveFetch!: (res: Response) => void;
    vi.spyOn(globalThis, "fetch").mockImplementation(
      () =>
        new Promise<Response>((resolve) => {
          resolveFetch = resolve;
        }),
    );

    render(<Probe />);
    let pending!: Promise<unknown>;
    act(() => {
      pending = apiRequest("/channels");
    });

    act(() => {
      vi.advanceTimersByTime(150);
    });
    expect(screen.getByTestId("bar").textContent).toBe("active");
    expect(screen.getByTestId("status").textContent).toBe("idle");

    act(() => {
      vi.advanceTimersByTime(600);
    });
    expect(screen.getByTestId("status").textContent).toBe("loading");

    act(() => {
      vi.advanceTimersByTime(3400);
    });
    expect(screen.getByTestId("status").textContent).toBe("slow");

    await act(async () => {
      resolveFetch(
        new Response(
          JSON.stringify({ data: { items: [] }, request_id: "r2" }),
          {
            status: 200,
          },
        ),
      );
      await pending;
    });

    expect(screen.getByTestId("status").textContent).toBe("idle");
    expect(screen.getByTestId("bar").textContent).toBe("finishing");

    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(screen.getByTestId("bar").textContent).toBe("idle");
  });

  it("ignores silent GET requests and non-GET mutations, and cleans up on abort", async () => {
    const controller = new AbortController();
    vi.spyOn(globalThis, "fetch").mockImplementation(
      (_input, init) =>
        new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener("abort", () => {
            reject(new DOMException("Aborted", "AbortError"));
          });
        }),
    );

    const silentReq = apiRequest("/dashboard", {
      silent: true,
      signal: controller.signal,
    });
    const postReq = apiRequest("/channels", {
      method: "POST",
      body: "{}",
      signal: controller.signal,
    });
    expect(getPendingRequestCount()).toBe(0);

    const trackedReq = apiRequest("/channels", { signal: controller.signal });
    expect(getPendingRequestCount()).toBe(1);

    controller.abort();
    await Promise.allSettled([silentReq, postReq, trackedReq]);
    expect(getPendingRequestCount()).toBe(0);
  });
});
