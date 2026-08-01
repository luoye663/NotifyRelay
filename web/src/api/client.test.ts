import { afterEach, describe, expect, it, vi } from "vitest";
import { APIError, apiRequest, onUnauthorized } from "./client";

describe("apiRequest", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    onUnauthorized(undefined);
    document.cookie = "notifyrelay_csrf=; Max-Age=0";
  });

  it("adds same-origin credentials and CSRF to mutations", async () => {
    document.cookie = "notifyrelay_csrf=csrf-value";
    const fetchMock = vi.fn().mockResolvedValue({
      ok: true,
      status: 200,
      headers: new Headers(),
      json: async () => ({ data: { saved: true }, request_id: "req-1" }),
    });
    vi.stubGlobal("fetch", fetchMock);
    await expect(
      apiRequest<{ saved: boolean }>("/settings", {
        method: "PUT",
        body: "{}",
      }),
    ).resolves.toEqual({ saved: true });
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/admin/v1/settings",
      expect.objectContaining({
        credentials: "same-origin",
        headers: expect.objectContaining({ "X-CSRF-Token": "csrf-value" }),
      }),
    );
  });

  it("preserves request ID and invalidates auth on 401", async () => {
    const invalidated = vi.fn();
    onUnauthorized(invalidated);
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: false,
        status: 401,
        headers: new Headers(),
        json: async () => ({
          error: { code: "UNAUTHORIZED", message: "需要登录" },
          request_id: "req-auth",
        }),
      }),
    );
    const error = await apiRequest("/dashboard").catch(
      (reason: unknown) => reason,
    );
    expect(error).toBeInstanceOf(APIError);
    expect((error as APIError).requestID).toBe("req-auth");
    expect(String(error)).toContain("req-auth");
    expect(invalidated).toHaveBeenCalledOnce();
  });
});
