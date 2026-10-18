import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

const css = readFileSync(path.resolve(__dirname, "../app/globals.css"), "utf8");
function palette(selector: string): Record<string, string> {
  const block = css.slice(css.indexOf(selector)).split("}")[0]!;
  return Object.fromEntries([...block.matchAll(/--([a-z-]+):\s*(#[a-f0-9]{6});/g)].map(match => [match[1]!, match[2]!]));
}
function luminance(hex: string) {
  const channels = [1, 3, 5].map(index => parseInt(hex.slice(index, index + 2), 16) / 255)
    .map(value => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
  return channels[0]! * 0.2126 + channels[1]! * 0.7152 + channels[2]! * 0.0722;
}
function contrast(first: string, second: string) {
  const a = luminance(first), b = luminance(second);
  return (Math.max(a, b) + 0.05) / (Math.min(a, b) + 0.05);
}

describe("semantic storefront colors", () => {
  for (const selector of [":root {", "html.dark {"]) {
    it(`${selector} keeps readable text and action colors`, () => {
      const colors = { ...palette(":root {"), ...palette(selector) };
      for (const surface of ["background", "surface", "surface-raised", "surface-inset"]) {
        for (const text of ["foreground", "muted", "accent", "cardano", "up", "down", "danger", "warning"]) {
          expect(contrast(colors[text]!, colors[surface]!), `${text} on ${surface}`).toBeGreaterThanOrEqual(4.5);
        }
      }
      for (const action of ["accent", "cardano", "up", "down"]) {
        expect(contrast(colors[action]!, colors[`${action}-ink`]!), `${action} action label`).toBeGreaterThanOrEqual(4.5);
      }
    });
  }
  it("keeps decoration out of pointer interaction and applies reduced motion to future components", () => {
    expect(css).toMatch(/\.brand-orbs \{[^}]*pointer-events: none/s);
    expect(css).toContain("@media (prefers-reduced-motion: reduce)");
    expect(css).toContain("animation: none !important");
    expect(css).toContain("transition: none !important");
    expect(css).not.toContain("@keyframes orb-morph");
    expect(css).toContain(".skip-link:focus");
  });
});
