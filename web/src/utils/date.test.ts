import { describe, expect, it } from "vitest";
import { datetimeLocalFromMillis, millisFromDatetimeLocal } from "./date";

describe("datetime-local filters", () => {
  it("round trips a minute-aligned local timestamp", () => {
    const value = new Date(2026, 7, 1, 12, 34, 0, 0).getTime();
    expect(millisFromDatetimeLocal(datetimeLocalFromMillis(value))).toBe(
      String(value),
    );
  });

  it("rejects missing and invalid values", () => {
    expect(datetimeLocalFromMillis("bad")).toBe("");
    expect(millisFromDatetimeLocal("bad")).toBe("");
    expect(millisFromDatetimeLocal("")).toBe("");
  });
});
