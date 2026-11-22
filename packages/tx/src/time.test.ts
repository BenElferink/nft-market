import { expect, it } from "vitest";
import { formatAgo } from "./time.ts";

const S = 1000, M = 60 * S, H = 60 * M, D = 24 * H;
const now = Date.parse("2026-11-22T12:00:00Z");

it.each([
  [0, "0s ago"], [999, "0s ago"], [S, "1s ago"], [59 * S, "59s ago"],
  [M, "1m ago"], [2 * M - 1, "1m ago"], [59 * M + 59 * S, "59m ago"],
  [H, "1h ago"], [48 * H - 1, "47h ago"],
  [48 * H, "2d ago"], [60 * D - 1, "59d ago"],
  [60 * D, "2mo ago"], [719 * D, "23mo ago"],
  [720 * D, "2y ago"], [3 * 365 * D, "3y ago"],
  [-5 * S, "0s ago"],
])("formats %d ms as %s", (elapsed, label) => {
  expect(formatAgo(now - elapsed, now)).toBe(label);
});
