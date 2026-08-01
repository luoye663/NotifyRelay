import { expect, test } from "@playwright/test";

test("completes setup and reaches the authenticated console", async ({
  page,
}) => {
  await page.route("**/api/admin/v1/**", async (route) => {
    const path = new URL(route.request().url()).pathname;
    if (path.endsWith("/setup/status")) {
      await route.fulfill({
        json: {
          data: { available: true, requires_token: false },
          request_id: "e2e-status",
        },
      });
      return;
    }
    await route.fulfill({
      status: 201,
      json: {
        data: {
          user: { id: "admin-1", username: "admin" },
          csrf_token: "csrf-once",
        },
        request_id: "e2e-setup",
      },
    });
  });
  await page.goto("/");
  await page.getByLabel("管理员用户名").fill("admin");
  await page.locator('input[name="password"]').fill("correct horse battery");
  await page.getByLabel("确认密码").fill("correct horse battery");
  await page.getByRole("button", { name: "创建管理员" }).click();
  await expect(page.getByRole("heading", { name: "系统已就绪" })).toBeVisible();
  expect(await page.evaluate(() => ({ ...localStorage }))).toEqual({});
});
