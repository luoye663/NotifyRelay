import { expect, test } from "@playwright/test";

async function navigate(page: import("@playwright/test").Page, name: string) {
  const menu = page.getByRole("button", { name: "打开导航" });
  if (await menu.isVisible()) await menu.click();
  await page.getByRole("link", { name, exact: true }).click();
}

async function expectMainControlsFit(page: import("@playwright/test").Page) {
  const violations = await page.locator("main").evaluate((main) =>
    [...main.querySelectorAll<HTMLElement>("button,input,select,textarea,a")]
      .filter((item) => {
        const rect = item.getBoundingClientRect();
        return rect.width > 0 && rect.height > 0;
      })
      .filter((item) => {
        const rect = item.getBoundingClientRect();
        return (
          rect.left < -1 ||
          rect.right > innerWidth + 1 ||
          item.scrollWidth > item.clientWidth + 2
        );
      })
      .map((item) => item.outerHTML.slice(0, 120)),
  );
  expect(violations).toEqual([]);
}

async function localDateTime(
  page: import("@playwright/test").Page,
  offsetMS: number,
) {
  return page.evaluate((offset) => {
    const date = new Date(Date.now() + offset);
    const pad = (value: number) => String(value).padStart(2, "0");
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}T${pad(date.getHours())}:${pad(date.getMinutes())}`;
  }, offsetMS);
}

test("live service login, session recovery, token and logout", async ({
  page,
}, testInfo) => {
  test.setTimeout(120_000);
  test.skip(!process.env.NOTIFYRELAY_LIVE_E2E, "requires an isolated Go API");

  await page.goto("/");
  await page.getByLabel("用户名").fill("live-admin");
  await page.locator('input[name="password"]').fill("live password 12345");
  await page.getByRole("button", { name: "登录", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Dashboard" })).toBeVisible();
  await expectMainControlsFit(page);
  const providerTypesResponse = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/admin/v1/provider-types" &&
      response.request().method() === "GET",
  );
  await navigate(page, "Channels");
  const providerTypes = await providerTypesResponse;
  expect(providerTypes.status()).toBe(200);
  const providerTypesBody = await providerTypes.json();
  expect(providerTypesBody.data.items).toEqual(
    expect.arrayContaining([
      expect.objectContaining({ type: "telegram", schema_version: 1 }),
    ]),
  );
  await expect(page.getByRole("heading", { name: "推送通道" })).toBeVisible();
  await page.getByRole("button", { name: "新建通道" }).click();
  await page.getByLabel("通道名称").fill(`fake-${testInfo.project.name}`);
  await page.getByLabel("Provider").selectOption("fake");
  await page.getByRole("button", { name: "保存通道" }).click();
  await page.getByLabel("通道 Provider").selectOption("fake");
  await page.getByLabel("通道状态").selectOption("disabled");
  await page.getByLabel("通道健康").selectOption("unknown");
  await page.getByRole("button", { name: "筛选" }).click();
  await expect
    .poll(() => new URL(page.url()).searchParams.get("provider"))
    .toBe("fake");
  await page.reload();
  await expect(page.getByLabel("通道 Provider")).toHaveValue("fake");
  const row = page
    .locator(".channel-row")
    .filter({ hasText: `fake-${testInfo.project.name}` });
  await expect(row).toContainText("已禁用");
  await row.getByRole("button", { name: "编辑" }).click();
  await page
    .getByLabel("通道名称")
    .fill(`fake-edited-${testInfo.project.name}`);
  await page.getByRole("button", { name: "保存通道" }).click();
  const edited = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` });
  await edited.getByRole("button", { name: "测试" }).click();
  await expect(
    page.getByText("测试任务已进入队列", { exact: false }),
  ).toBeVisible();
  const burstTests = await page.evaluate(async (name) => {
    const csrf = decodeURIComponent(
      document.cookie
        .split("; ")
        .find((value) => value.startsWith("notifyrelay_csrf="))
        ?.split("=")[1] ?? "",
    );
    const channels = await fetch("/api/admin/v1/channels", {
      credentials: "same-origin",
    }).then((response) => response.json());
    const channel = channels.data.items.find(
      (item: { name: string }) => item.name === name,
    );
    const statuses = await Promise.all(
      Array.from({ length: 25 }, () =>
        fetch(`/api/admin/v1/channels/${channel.id}/test`, {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf },
          body: "{}",
        }).then((response) => response.status),
      ),
    );
    return statuses.every((status) => status === 202);
  }, `fake-edited-${testInfo.project.name}`);
  expect(burstTests).toBe(true);
  await navigate(page, "Deliveries");
  await page.getByLabel("Provider").fill("fake");
  await page
    .getByLabel("开始时间")
    .fill(await localDateTime(page, -60 * 60 * 1000));
  await page
    .getByLabel("结束时间")
    .fill(await localDateTime(page, 60 * 60 * 1000));
  await page.getByRole("button", { name: "筛选" }).click();
  await expect
    .poll(() => new URL(page.url()).searchParams.has("from_ms"))
    .toBe(true);
  await page.reload();
  await expect(page.getByLabel("Provider")).toHaveValue("fake");
  await expect
    .poll(() =>
      page
        .locator(".channel-row")
        .filter({ hasText: `fake-edited-${testInfo.project.name}` })
        .count(),
    )
    .toBeGreaterThanOrEqual(15);
  await expectMainControlsFit(page);
  await expect(
    page
      .locator(".channel-row")
      .filter({ hasText: `fake-edited-${testInfo.project.name}` })
      .filter({ hasText: "fake · test" })
      .filter({ hasText: "succeeded" })
      .first(),
  ).toBeVisible({ timeout: 5_000 });
  await navigate(page, "Channels");
  const digestChannel = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` });
  await digestChannel.getByRole("button", { name: "启用" }).click();
  const digestSetup = await page.evaluate(async (project) => {
    const csrf = decodeURIComponent(
      document.cookie
        .split("; ")
        .find((value) => value.startsWith("notifyrelay_csrf="))
        ?.split("=")[1] ?? "",
    );
    const admin = async (path: string, body?: unknown) => {
      const response = await fetch(`/api/admin/v1${path}`, {
        method: body === undefined ? "GET" : "POST",
        credentials: "same-origin",
        headers: {
          "Content-Type": "application/json",
          ...(body === undefined ? {} : { "X-CSRF-Token": csrf }),
        },
        ...(body === undefined ? {} : { body: JSON.stringify(body) }),
      });
      return { status: response.status, body: await response.json() };
    };
    const channels = await admin("/channels");
    const channel = channels.body.data.items.find(
      (item: { name: string }) => item.name === `fake-edited-${project}`,
    );
    const template = await admin("/templates", {
      name: `digest-target-${project}`,
      provider_type: "fake",
      format: "text",
      subject_template: "",
      title_template: "{{ .Title }}",
      body_template: "{{ .Content }}",
      extra_template_fields: {},
      enabled: true,
    });
    const route = await admin("/routes", {
      name: `digest-route-${project}`,
      priority: 5,
      enabled: true,
      stop_on_match: true,
      match: {
        all: [{ field: "route_key", op: "eq", value: `digest-${project}` }],
      },
      targets: [
        {
          channel_id: channel.id,
          template_id: template.body.data.id,
          enabled: true,
          delivery_mode: "digest",
          delivery_priority: 9,
          aggregate_window_ms: 5000,
          aggregate_key_template: '{{ metadata "service" }}',
          aggregate_max_items: 3,
          aggregate_overflow: "count_only",
          max_attempts_override: 2,
        },
      ],
    });
    const token = await admin("/api-tokens", {
      name: `digest-token-${project}`,
      scopes: ["messages:send"],
      rate_per_second: 100,
      burst: 100,
    });
    const submitted = await fetch("/api/v1/messages", {
      method: "POST",
      headers: {
        "Content-Type": "application/json",
        Authorization: `Bearer ${token.body.data.token}`,
      },
      body: JSON.stringify({
        title: `Live digest ${project}`,
        content: "CPU threshold exceeded",
        route_key: `digest-${project}`,
        level: "critical",
        metadata: { service: `live-${project}` },
      }),
    });
    return {
      channelStatus: channels.status,
      templateStatus: template.status,
      routeStatus: route.status,
      tokenStatus: token.status,
      submitStatus: submitted.status,
      token: token.body.data.token as string,
    };
  }, testInfo.project.name);
  expect(digestSetup).toEqual(
    expect.objectContaining({
      channelStatus: 200,
      templateStatus: 201,
      routeStatus: 201,
      tokenStatus: 201,
      submitStatus: 202,
    }),
  );
  await navigate(page, "Digests");
  const digestRow = page
    .locator(".digest-row")
    .filter({ hasText: `live-${testInfo.project.name}` });
  await expect(digestRow).toContainText("1 / 1 / 0");
  await digestRow.getByRole("button", { name: "立即关闭" }).click();
  await page
    .getByRole("dialog", { name: "关闭摘要桶" })
    .getByRole("button", { name: "立即关闭" })
    .click();
  const lateDigest = await page.evaluate(
    async ({ project, token }) => {
      const response = await fetch("/api/v1/messages", {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Authorization: `Bearer ${token}`,
        },
        body: JSON.stringify({
          title: "Late digest event",
          content: "must be rejected after manual close",
          route_key: `digest-${project}`,
          metadata: { service: `live-${project}` },
        }),
      });
      const body = await response.json();
      return { status: response.status, code: body.error?.code };
    },
    { project: testInfo.project.name, token: digestSetup.token },
  );
  expect(lateDigest).toEqual({ status: 409, code: "DIGEST_WINDOW_CLOSED" });
  await expect(digestRow).toContainText("flushed", { timeout: 5_000 });
  await digestRow.click();
  await expect(page.getByText("输出投递：", { exact: false })).toBeVisible();
  const cursorAccepted = await page.evaluate(
    async ({ project, token }) => {
      const statuses = await Promise.all(
        Array.from({ length: 51 }, (_, index) =>
          fetch("/api/v1/messages", {
            method: "POST",
            headers: {
              "Content-Type": "application/json",
              Authorization: `Bearer ${token}`,
            },
            body: JSON.stringify({
              title: `Cursor ${project} ${index}`,
              content: "cursor pagination fixture",
              route_key: `cursor-${project}`,
            }),
          }).then((response) => response.status),
        ),
      );
      return statuses.every((status) => status === 202);
    },
    { project: testInfo.project.name, token: digestSetup.token },
  );
  expect(cursorAccepted).toBe(true);
  await navigate(page, "Messages");
  await page
    .getByLabel("全文搜索")
    .fill(`Live digest ${testInfo.project.name}`);
  await page
    .getByLabel("开始时间")
    .fill(await localDateTime(page, 60 * 60 * 1000));
  await page
    .getByLabel("结束时间")
    .fill(await localDateTime(page, -60 * 60 * 1000));
  await page.getByRole("button", { name: "筛选" }).click();
  await expect(page.getByRole("alert")).toContainText(
    "开始时间不能晚于结束时间",
  );
  await page
    .getByLabel("开始时间")
    .fill(await localDateTime(page, -60 * 60 * 1000));
  await page
    .getByLabel("结束时间")
    .fill(await localDateTime(page, 60 * 60 * 1000));
  await page.getByRole("button", { name: "筛选" }).click();
  const messageRow = page
    .locator(".data-row.selectable")
    .filter({ hasText: `Live digest ${testInfo.project.name}` });
  await expect(messageRow).toBeVisible();
  await page.reload();
  await expect(page.getByLabel("全文搜索")).toHaveValue(
    `Live digest ${testInfo.project.name}`,
  );
  await expect(page.getByLabel("开始时间")).not.toHaveValue("");
  await expect(messageRow).toBeVisible();
  await messageRow.click();
  await expect(page.locator(".detail-panel")).toContainText(
    "CPU threshold exceeded",
  );
  await page.getByLabel("全文搜索").fill("");
  await page.getByRole("button", { name: "筛选" }).click();
  await expect(page.getByRole("button", { name: "下一页" })).toBeEnabled();
  await page.getByRole("button", { name: "下一页" }).click();
  await expect
    .poll(() => new URL(page.url()).searchParams.has("cursor"))
    .toBe(true);
  await expect(page.getByRole("button", { name: "上一页" })).toBeEnabled();
  await page.getByRole("button", { name: "上一页" }).click();
  await navigate(page, "Settings");
  await page.getByLabel("默认时区").fill("Invalid/Zone");
  await page.getByRole("button", { name: "保存设置" }).click();
  await expect(page.getByRole("alert")).toContainText("参数不合法");
  await page.getByLabel("默认时区").fill("Asia/Shanghai");
  await page.getByRole("button", { name: "保存设置" }).click();
  await expect(page.getByText("设置已保存", { exact: false })).toBeVisible();
  for (const operation of ["Checkpoint", "Integrity Check", "创建备份"]) {
    await page.getByLabel("管理员密码").fill("live password 12345");
    await page.getByRole("button", { name: operation, exact: true }).click();
    await page
      .getByRole("dialog", { name: "执行维护操作" })
      .getByRole("button", { name: "执行" })
      .click();
    const expected =
      operation === "Checkpoint"
        ? "Checkpoint 完成"
        : operation === "Integrity Check"
          ? "完整性检查"
          : "备份已创建";
    await expect(page.locator(".validation-success")).toContainText(expected);
    await expect(
      page.getByRole("button", { name: operation, exact: true }),
    ).toBeEnabled();
  }
  await expect(
    page.locator(".data-row").filter({ hasText: ".db" }).first(),
  ).toBeVisible();
  await expect(page.locator("main")).not.toContainText("master.key");
  const liveBackup = await page.evaluate(async (project) => {
    const csrf = decodeURIComponent(
      document.cookie
        .split("; ")
        .find((value) => value.startsWith("notifyrelay_csrf="))
        ?.split("=")[1] ?? "",
    );
    const reauth = await fetch("/api/admin/v1/auth/re-auth", {
      method: "POST",
      credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf },
      body: JSON.stringify({ password: "live password 12345" }),
    }).then((response) => response.json());
    const channels = await fetch("/api/admin/v1/channels", {
      credentials: "same-origin",
    }).then((response) => response.json());
    const channel = channels.data.items.find(
      (item: { name: string }) => item.name === `fake-edited-${project}`,
    );
    const backup = fetch("/api/admin/v1/backups", {
      method: "POST",
      credentials: "same-origin",
      headers: {
        "Content-Type": "application/json",
        "X-CSRF-Token": csrf,
        "X-Reauth-Token": reauth.data.token,
      },
      body: "{}",
    }).then((response) => response.status);
    const deliveries = Promise.all(
      Array.from({ length: 20 }, () =>
        fetch(`/api/admin/v1/channels/${channel.id}/test`, {
          method: "POST",
          credentials: "same-origin",
          headers: { "Content-Type": "application/json", "X-CSRF-Token": csrf },
          body: "{}",
        }).then((response) => response.status),
      ),
    );
    return { backup: await backup, deliveries: await deliveries };
  }, testInfo.project.name);
  expect(liveBackup.backup).toBe(201);
  expect(liveBackup.deliveries.every((status) => status === 202)).toBe(true);
  await navigate(page, "Audit");
  await page.getByLabel("Action").fill("settings.update");
  await page
    .getByLabel("开始时间")
    .fill(await localDateTime(page, -60 * 60 * 1000));
  await page
    .getByLabel("结束时间")
    .fill(await localDateTime(page, 60 * 60 * 1000));
  await page.getByRole("button", { name: "筛选" }).click();
  await page.reload();
  await expect(page.getByLabel("Action")).toHaveValue("settings.update");
  await expect(
    page.locator(".audit-row").filter({ hasText: "settings.update" }).first(),
  ).toBeVisible();
  await expectMainControlsFit(page);
  await navigate(page, "Deliveries");
  await expect(
    page
      .locator(".channel-row")
      .filter({ hasText: `fake-edited-${testInfo.project.name}` })
      .filter({ hasText: "system" })
      .filter({ hasText: "succeeded" }),
  ).toBeVisible({ timeout: 5_000 });
  await navigate(page, "Channels");
  await page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` })
    .getByRole("button", { name: "禁用" })
    .click();
  const retryChannel = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` });
  await retryChannel.getByRole("button", { name: "编辑" }).click();
  await page
    .locator("label")
    .filter({ hasText: /^结果/ })
    .locator("select")
    .selectOption("server_error");
  await page.getByRole("button", { name: "保存通道" }).click();
  await retryChannel.getByRole("button", { name: "测试" }).click();
  await navigate(page, "Deliveries");
  const retryDelivery = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` })
    .filter({ hasText: "retry" });
  await expect(retryDelivery).toBeVisible({ timeout: 5_000 });
  await page.getByRole("button", { name: "死信" }).click();
  const deadDelivery = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` })
    .filter({ hasText: "dead" });
  await expect(deadDelivery).toBeVisible({ timeout: 12_000 });
  await deadDelivery.getByRole("button", { name: "详情" }).click();
  await expect(page.getByText("Attempt 3 · permanent_failure")).toBeVisible();
  await navigate(page, "Channels");
  const repairChannel = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` });
  await repairChannel.getByRole("button", { name: "编辑" }).click();
  await page
    .locator("label")
    .filter({ hasText: /^结果/ })
    .locator("select")
    .selectOption("success");
  await page.getByRole("button", { name: "保存通道" }).click();
  await navigate(page, "Deliveries");
  await page.getByRole("button", { name: "死信" }).click();
  const replayDead = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` })
    .filter({ hasText: "dead" });
  await replayDead.getByRole("checkbox").check();
  const batchResponse = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname ===
        "/api/admin/v1/dead-letters/replay-batch" &&
      response.request().method() === "POST",
  );
  await page.getByRole("button", { name: "重放所选" }).click();
  await page
    .getByRole("dialog", { name: "批量重放死信" })
    .getByRole("button", { name: "重放所选" })
    .click();
  const replayID = (await (await batchResponse).json()).data.delivery_ids[0];
  await page.getByRole("button", { name: "全部" }).click();
  await expect
    .poll(() =>
      page.evaluate(async (id) => {
        const response = await fetch(`/api/admin/v1/deliveries/${id}`, {
          credentials: "same-origin",
        });
        return (await response.json()).data.status;
      }, replayID),
    )
    .toBe("succeeded");
  await navigate(page, "Channels");
  const editedAfterDelivery = page
    .locator(".channel-row")
    .filter({ hasText: `fake-edited-${testInfo.project.name}` });
  await editedAfterDelivery.getByRole("button", { name: "启用" }).click();
  await expect(editedAfterDelivery).toContainText("已启用");
  await editedAfterDelivery.getByRole("button", { name: "禁用" }).click();
  await expect(editedAfterDelivery).toContainText("已禁用");
  await editedAfterDelivery.getByRole("button", { name: "归档" }).click();
  await page
    .getByRole("dialog", { name: "归档通道" })
    .getByRole("button", { name: "归档" })
    .click();
  await expect(editedAfterDelivery).toContainText("已归档");
  await navigate(page, "Templates");
  await page.getByRole("button", { name: /内置模板/ }).click();
  const generic = page
    .locator(".template-row")
    .filter({ hasText: "Generic JSON" });
  await generic.getByRole("button", { name: "预览模板" }).click();
  await expect(
    page.getByRole("heading", { name: "预览内置模板" }),
  ).toBeVisible();
  await page.getByRole("button", { name: "克隆并编辑" }).click();
  await expect(page.getByRole("heading", { name: "编辑模板" })).toBeVisible();
  await page.getByLabel("模板名称").fill(`generic-${testInfo.project.name}`);
  await page
    .getByLabel("正文模板")
    .fill(
      '{"project":{{ json .Source }},"server":{{ json (metadata "server.name") }},"local_time":{{ json (date "15:04 -07:00" (localTime .CreatedAt)) }}}',
    );
  const previewResponse = page.waitForResponse(
    (response) =>
      new URL(response.url()).pathname === "/api/admin/v1/templates/preview" &&
      response.request().method() === "POST",
  );
  await page.getByRole("button", { name: "刷新预览" }).click();
  expect((await previewResponse).status()).toBe(200);
  await expect(page.locator(".payload-preview")).toContainText("api-01");
  await expect(page.locator(".payload-preview")).toContainText("08:00 +08:00");
  await page.getByRole("button", { name: "保存模板" }).click();
  await expect(
    page
      .locator(".template-row")
      .filter({ hasText: `generic-${testInfo.project.name}` }),
  ).toContainText("v2");
  if (testInfo.project.name === "desktop-chromium") {
    await navigate(page, "Routes");
    await page.getByRole("button", { name: "新建" }).click();
    await page.locator(".route-editor textarea").fill(
      JSON.stringify({
        name: `ui-route-${testInfo.project.name}`,
        priority: 900,
        enabled: true,
        stop_on_match: false,
        match: { all: [], any: [], none: [] },
        targets: [],
      }),
    );
    const createRouteResponse = page.waitForResponse(
      (response) =>
        new URL(response.url()).pathname === "/api/admin/v1/routes" &&
        response.request().method() === "POST",
    );
    await page
      .locator(".route-editor")
      .getByRole("button", { name: "保存" })
      .click();
    const createdRouteResponse = await createRouteResponse;
    expect(createdRouteResponse.status()).toBe(201);
    expect((await createdRouteResponse.json()).data.name).toBe(
      `ui-route-${testInfo.project.name}`,
    );
    await expect(page.locator(".route-editor")).toBeHidden();
    await navigate(page, "Tokens");
    await page.getByRole("button", { name: "创建令牌", exact: true }).click();
    await page.getByLabel("名称").fill(`ui-token-${testInfo.project.name}`);
    await page.getByRole("button", { name: "创建令牌", exact: true }).click();
    const tokenDialog = page.getByRole("dialog", {
      name: "一次性 API Token",
    });
    await expect(tokenDialog).toBeVisible();
    await tokenDialog.getByLabel("我已安全保存此令牌").check();
    await tokenDialog.getByRole("button", { name: "关闭" }).click();
    await expect(tokenDialog).toBeHidden();
    expect(await page.evaluate(() => ({ ...localStorage }))).toEqual({});
    await navigate(page, "Templates");
  }
  await page.reload();
  await expect(page.getByRole("heading", { name: "消息模板" })).toBeVisible();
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
  await expect(page.getByRole("heading", { name: "消息模板" })).toBeVisible();
  expect(await page.evaluate(() => ({ ...localStorage }))).toEqual({});
});
