import { expect, test } from "@playwright/test";

test("live service login, session recovery, token and logout", async ({
  page,
}, testInfo) => {
  test.skip(!process.env.NOTIFYRELAY_LIVE_E2E, "requires an isolated Go API");

  const channelWrites: string[] = [];
  page.on("request", (request) => {
    const path = new URL(request.url()).pathname;
    if (
      path.startsWith("/api/admin/v1/channels") &&
      request.method() !== "GET"
    ) {
      channelWrites.push(`${request.method()} ${path}`);
    }
  });

  await page.goto("/");
  await page.getByLabel("用户名").fill("live-admin");
  await page.locator('input[name="password"]').fill("live password 12345");
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.getByRole("heading", { name: "系统已就绪" })).toBeVisible();
  const providerTypesResponse = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/admin/v1/provider-types" &&
      response.request().method() === "GET",
  );
  await page.getByRole("button", { name: "新建通道" }).click();
  const providerTypes = await providerTypesResponse;
  expect(providerTypes.status()).toBe(200);
  const providerTypesBody = await providerTypes.json();
  expect(providerTypesBody.data.items).toEqual(
    expect.arrayContaining([
      expect.objectContaining({ type: "telegram", schema_version: 1 }),
    ]),
  );
  await page.getByLabel("Provider").selectOption("telegram");
  await expect(page.getByText("Bot Token", { exact: false })).toBeVisible();
  await expect(page.getByText("Chat ID", { exact: false })).toBeVisible();
  await expect(page.getByText("Schema v1", { exact: true })).toBeVisible();
  await page.reload();
  await expect(page.getByRole("heading", { name: "系统已就绪" })).toBeVisible();
  const tokenResult = await page.evaluate(async (tokenName) => {
    const csrf = document.cookie
      .split("; ")
      .find((value) => value.startsWith("notifyrelay_csrf="))
      ?.split("=")[1];
    const created = await fetch("/api/admin/v1/api-tokens", {
      method: "POST",
      credentials: "same-origin",
      headers: {
        "Content-Type": "application/json",
        "X-CSRF-Token": decodeURIComponent(csrf ?? ""),
      },
      body: JSON.stringify({ name: tokenName, scopes: ["messages:send"] }),
    });
    const createdBody = await created.json();
    const listed = await fetch("/api/admin/v1/api-tokens", {
      credentials: "same-origin",
    });
    return {
      created: createdBody.data.token as string,
      createdStatus: created.status,
      list: await listed.text(),
    };
  }, `live-e2e-${testInfo.project.name}`);
  expect(tokenResult.createdStatus).toBe(201);
  expect(tokenResult.created).toMatch(/^nr_live_[A-Za-z0-9_-]{43}$/);
  expect(tokenResult.list).not.toContain(tokenResult.created);

  await page.getByRole("button", { name: "退出登录" }).click();
  await expect(
    page.getByRole("heading", { name: "登录 NotifyRelay" }),
  ).toBeVisible();
  await page.getByLabel("用户名").fill("live-admin");
  await page.locator('input[name="password"]').fill("live password 12345");
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.getByRole("heading", { name: "系统已就绪" })).toBeVisible();
  expect(channelWrites).toEqual([]);
  expect(await page.evaluate(() => ({ ...localStorage }))).toEqual({});
});
