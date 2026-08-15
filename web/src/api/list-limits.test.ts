import { afterEach, describe, expect, it, vi } from "vitest";

import { deliveryAPI } from "../deliveries/api";
import { managementAPI } from "./management";

function successfulResponse() {
  return {
    ok: true,
    status: 200,
    headers: new Headers(),
    json: async () => ({ data: { items: [] }, request_id: "request-1" }),
  } as Response;
}

describe("record list limits", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("requests 20 records for every paginated management list", async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL) =>
      successfulResponse(),
    );
    vi.stubGlobal("fetch", fetchMock);

    await managementAPI.messages({ status: "routed" });
    await managementAPI.audit({ actor: "admin" });
    await deliveryAPI.list(false, { status: "retry" });
    await deliveryAPI.list(true, { provider: "webhook" });

    expect(fetchMock.mock.calls.map(([url]) => String(url))).toEqual([
      "/api/admin/v1/messages?status=routed&limit=20",
      "/api/admin/v1/audit-logs?actor=admin&limit=20",
      "/api/admin/v1/deliveries?status=retry&limit=20",
      "/api/admin/v1/dead-letters?provider=webhook&limit=20",
    ]);
  });

  it("does not allow a caller to override the 20-record limit", async () => {
    const fetchMock = vi.fn(async (_input: RequestInfo | URL) =>
      successfulResponse(),
    );
    vi.stubGlobal("fetch", fetchMock);

    await managementAPI.messages({ limit: "200" });
    await deliveryAPI.list(false, { limit: "200" });

    expect(fetchMock.mock.calls.map(([url]) => String(url))).toEqual([
      "/api/admin/v1/messages?limit=20",
      "/api/admin/v1/deliveries?limit=20",
    ]);
  });
});
