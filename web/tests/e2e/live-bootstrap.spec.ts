import { expect, test } from "@playwright/test";

test("initializes the live service once", async ({ page }) => {
  test.skip(!process.env.NOTIFYRELAY_LIVE_E2E, "requires an isolated Go API");

  await page.goto("/");
  await page.getByLabel("管理员用户名").fill("live-admin");
  await page.locator('input[name="password"]').fill("live password 12345");
  await page.getByLabel("确认密码").fill("live password 12345");
  await page.getByRole("button", { name: "创建管理员" }).click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  expect(await page.evaluate(() => ({ ...localStorage }))).toEqual({});
});
