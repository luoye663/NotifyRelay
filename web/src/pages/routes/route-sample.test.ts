import { expect, it } from "vitest";
import { messageValue, readMessage, toForm } from "./route-sample";

it("表单修改普通字段时保留 JSON 的嵌套结构、原始类型、特殊键名和其他消息字段", () => {
  const original = {
    url: "https://example.com",
    content_format: "markdown",
    tags: ["prod,api", "数据库"],
    metadata: {
      service: { name: "db", retry: 3, ready: true },
      extra: [1, false, null],
      empty: {},
      version: null,
    },
  };
  const parsed = readMessage({ mode: "json", text: JSON.stringify(original) });
  const form = toForm(parsed.message!);
  form.message = { ...form.message, level: "warning" };
  expect(form.rows).toContainEqual({ path: "service.retry", value: 3 });
  const message = readMessage(form).message!;
  expect(message).toEqual({ ...original, level: "warning" });
  expect(messageValue(message, "metadata.service.ready")).toBe("true");
  expect(messageValue(message, "metadata.version")).toBe("null");
  expect(messageValue(message, "metadata.unknown")).toBe("未填写");

  const literal = { metadata: { "service.name": "db" } };
  expect(readMessage(toForm(literal)).message).toEqual(literal);
  expect(messageValue(literal, "metadata.service.name")).toBe("未填写");
});

it("元数据路径允许共用父对象，拒绝重复或互相覆盖的路径", () => {
  const form = toForm({});
  const input = (...paths: string[]) =>
    readMessage({ ...form, rows: paths.map((path) => ({ path, value: "v" })) });
  expect(input("service.name", "service.region").message?.metadata).toEqual({
    service: { name: "v", region: "v" },
  });
  expect(input("service", "service.name").error).toMatch(/冲突/);
  expect(input("service.name", "service").error).toMatch(/冲突/);
  expect(input("region", "region").error).toMatch(/重复/);
  expect(input("service..name").error).toMatch(/完整/);
  expect(input("__proto__.name").message?.metadata).toEqual({
    ["__proto__"]: { name: "v" },
  });
  expect({}).not.toHaveProperty("name");
});

it("JSON 模式阻止错误字段类型、未支持字段和无法精确传递的整数", () => {
  for (const text of [
    '{"tags":"prod"}',
    '{"metadata":[]}',
    '{"level":10}',
    '{"channel_ids":[]}',
    '{"metadata":{"id":9007199254740993}}',
  ]) {
    expect(readMessage({ mode: "json", text }).error).toBeTruthy();
  }
});
