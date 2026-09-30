import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
import {
  BRAND_CARDANO,
  BRAND_DOWN,
  BRAND_UP,
  BRAND_VIOLET,
} from "@aggro/types";

const css = readFileSync(
  path.resolve(__dirname, "../app/globals.css"),
  "utf8",
);

function cssBlock(source: string, header: string): string {
  const start = source.indexOf(header);
  if (start < 0) throw new Error(`missing ${header}`);
  const brace = source.indexOf("{", start);
  let depth = 0;
  for (let i = brace; i < source.length; i += 1) {
    if (source[i] === "{") depth += 1;
    if (source[i] === "}") {
      depth -= 1;
      if (depth === 0) return source.slice(brace + 1, i);
    }
  }
  throw new Error(`unclosed ${header}`);
}

function vars(block: string): Record<string, string> {
  const out: Record<string, string> = {};
  for (const match of block.matchAll(/--([a-z0-9-]+):\s*([^;]+);/g)) {
    out[match[1]!] = match[2]!.trim();
  }
  return out;
}

const root = vars(cssBlock(css, ":root {"));
const dark = vars(cssBlock(css, "html.dark {"));

describe("painted design tokens", () => {
  it("locks the light palette against the canonical brand swatches", () => {
    expect(root.accent).toBe(BRAND_VIOLET);
    expect(root.cardano).toBe(BRAND_CARDANO);
    expect(root.up).toBe(BRAND_UP);
    expect(root.down).toBe(BRAND_DOWN);
    expect(root.background).toBe("#f3f1f7");
    expect(root.foreground).toBe("#161221");
    expect(root.muted).toBe("#6b6580");
    expect(root["accent-ink"]).toBe("#ffffff");
    expect(root["cardano-ink"]).toBe("#ffffff");
    expect(root["midnight-ink"]).toBe("#ffffff");
    expect(root["up-ink"]).toBe("#ffffff");
    expect(root["down-ink"]).toBe("#ffffff");
    expect(root.danger).toBe("#e11d48");
    expect(root["midnight-blob"]).toBe("#000000");
    expect(root["midnight-blob"]).not.toBe(BRAND_CARDANO);
  });

  it("lifts chain and accent inks for dark glass", () => {
    expect(dark.background).toBe("#07060b");
    expect(dark.foreground).toBe("#f5f2ff");
    expect(dark.muted).toBe("#a8a2bd");
    expect(dark.accent).toBe("#a78bff");
    expect(dark["accent-ink"]).toBe("#1a1038");
    expect(dark.cardano).toBe("#7aa3ff");
    expect(dark["cardano-ink"]).toBe("#0a1428");
    expect(dark["midnight-blob"]).toBe("#ffffff");
    expect(dark["midnight-ink"]).toBe("#07060b");
    expect(dark.danger).toBe("#fb7185");
    expect(dark.up).toBe("#34d399");
    expect(dark["up-ink"]).toBe("#062418");
    expect(dark.down).toBe("#f0a8c0");
    expect(dark["down-ink"]).toBe("#2a1018");
    expect(dark.accent).not.toBe(root.accent);
    expect(dark.cardano).not.toBe(root.cardano);
  });

  it("keeps glass, glow, and scrollbar recipes on both themes", () => {
    for (const theme of [root, dark]) {
      expect(theme.card).toMatch(/^rgba\(/);
      expect(theme.border).toMatch(/^rgba\(/);
      expect(theme.glass).toMatch(/^rgba\(/);
      expect(theme["glass-strong"]).toMatch(/^rgba\(/);
      expect(theme["glass-shine"]).toMatch(/^rgba\(/);
      expect(theme.glow).toMatch(/^rgba\(/);
      expect(theme["glow-cardano"]).toMatch(/^rgba\(/);
      expect(theme["glow-midnight"]).toMatch(/^rgba\(/);
      expect(theme["glow-down"]).toMatch(/^rgba\(/);
    }
    expect(root["scrollbar-size"]).toBe("10px");
    expect(root["scrollbar-track"]).toContain("var(--background)");
    expect(root["scrollbar-thumb"]).toContain("var(--muted)");
    expect(root["scrollbar-thumb-hover"]).toContain("var(--accent)");
  });
});

describe("component chrome", () => {
  it("paints primary actions with accent and a pill radius", () => {
    const primary = cssBlock(css, ".btn-primary {");
    expect(primary).toContain("border-radius: 999px");
    expect(primary).toContain("background: var(--accent)");
    expect(primary).toContain("color: var(--accent-ink) !important");
    expect(cssBlock(css, ".btn-primary:disabled,")).toContain("opacity: 0.42");
    expect(cssBlock(css, ".btn-ghost {")).toContain("background: var(--glass)");
    expect(cssBlock(css, ".btn-ghost-invert {")).toContain("background: var(--foreground)");
    expect(cssBlock(css, ".btn-ghost-invert {")).toContain("color: var(--background)");
    expect(cssBlock(css, ".btn-up {")).toContain("background: var(--up)");
    expect(css).toMatch(/\.btn-down \{\s*background: var\(--down\)/);
  });

  it("keeps badges frosted, sentence case, sized, and subtly tinted", () => {
    const badge = cssBlock(css, ".badge,");
    expect(badge).toContain("text-transform: none");
    expect(badge).toContain("background: var(--badge-fill)");
    expect(badge).toContain("color: var(--foreground)");
    expect(badge).toContain("backdrop-filter: blur(22px) saturate(1.7)");
    expect(cssBlock(css, ".badge-m,")).toContain("font-size: 12px");
    expect(cssBlock(css, ".badge-s,")).toContain("font-size: 10px");
    expect(cssBlock(css, ".badge-l,")).toContain("font-size: 14px");
    expect(cssBlock(css, ".badge-accent,")).toContain("var(--accent)");
    expect(cssBlock(css, ".badge-cardano,")).toContain("var(--cardano)");
    expect(cssBlock(css, ".badge-midnight,")).toContain("var(--foreground)");
    expect(cssBlock(css, ".badge-up,")).toContain("var(--up)");
    expect(cssBlock(css, ".badge-down,")).toContain("var(--down)");
  });

  it("locks sticky header, feed headline, and PRO sheen", () => {
    const header = cssBlock(css, ".site-header {");
    expect(header).toContain("position: sticky");
    expect(header).toContain("top: 0");
    expect(header).toContain("z-index: 80");
    expect(css).toContain(".site-header::after");
    const headline = cssBlock(css, ".headline-feed {");
    expect(headline).toContain("var(--cardano)");
    expect(headline).toContain("var(--accent)");
    expect(headline).toContain("var(--midnight-blob)");
    expect(headline).toContain("var(--muted)");
    expect(headline).toContain("color: transparent");
    const pro = cssBlock(css, ".pro-tag {");
    expect(pro).toContain("font-size: 10px");
    expect(pro).toContain("letter-spacing: 0.12em");
    expect(pro).toContain("color: var(--pro-tone)");
    expect(pro).toContain("background: color-mix(in srgb, var(--pro-tone)");
    expect(cssBlock(css, ".pro-tag,")).toContain("--pro-tone: var(--accent)");
    expect(css).toContain('.pro-tag[data-tone="cardano"]');
    expect(css).toContain('.pro-tag[data-tone="midnight"]');
    expect(css).toContain(".footer-pro {\n  color: var(--pro-tone);");
  });

  it("keeps activity kind dots on semantic colors", () => {
    expect(cssBlock(css, ".kind-list {")).toContain("var(--down)");
    expect(cssBlock(css, ".kind-bid {")).toContain("var(--accent)");
    expect(cssBlock(css, ".kind-sale {")).toContain("var(--up)");
    expect(cssBlock(css, ".kind-pool {")).toContain("var(--cardano)");
  });

  it("styles ranked list quote boxes for chain and sold time", () => {
    expect(cssBlock(css, ".ranked-list-quote {")).toContain("background: var(--glass)");
    expect(cssBlock(css, ".ranked-list-quote-chain-cardano {")).toContain("var(--cardano)");
    expect(css).toContain(".ranked-list-quote-chain-midnight");
  });

  it("masks chain marks with foreground so icons follow the theme", () => {
    expect(cssBlock(css, ".chain-mark {")).toContain("background-color: var(--foreground)");
    expect(cssBlock(css, ".chain-mark {")).toContain("mask-image: var(--chain-mark-src)");
    expect(css).toContain('.chain-mark[data-chain="cardano"]');
    expect(css).toContain('.chain-mark[data-chain="midnight"]');
  });

  it("marquees the hero venue banner with edge fades", () => {
    expect(cssBlock(css, ".hero-venue-banner {")).toContain("overflow: hidden");
    expect(cssBlock(css, ".hero-venue-banner-track {")).toContain(
      "animation: hero-venue-marquee",
    );
    expect(css).toContain("@keyframes hero-venue-marquee");
  });

  it("draws a heartbeat wave beside the live hero badge", () => {
    expect(cssBlock(css, ".hero-live-row {")).toContain("display: inline-flex");
    expect(cssBlock(css, ".hero-live-wave {")).toContain("mask-image: linear-gradient");
    expect(cssBlock(css, ".hero-live-wave-path {")).toContain("stroke: var(--up)");
    expect(cssBlock(css, ".hero-live-wave-dot {")).toContain("fill: var(--up)");
  });

  it("snaps the sold carousel and hides its scrollbar", () => {
    const carousel = cssBlock(css, ".sale-carousel {");
    expect(carousel).toContain("scroll-snap-type: x mandatory");
    expect(carousel).toContain("scrollbar-width: none");
    expect(css).toContain("@media (min-width: 640px)");
    expect(css).toContain("grid-auto-columns: calc((100% - 1.5rem) / 3)");
    expect(css).toContain("grid-auto-columns: calc((100% - 2.25rem) / 4)");
  });

  it("freezes motion recipes when the user asks for reduced motion", () => {
    const reduced = css.slice(css.indexOf("@media (prefers-reduced-motion: reduce)"));
    for (const selector of [
      ".headline-feed",
      ".brand-orb",
      ".pro-tag",
      ".pulse-dot",
      ".hero-live-wave-dot",
      ".aggro-mark-orbit",
      ".drawer-panel",
      ".card-hover",
    ]) {
      expect(reduced).toContain(selector);
    }
    expect(reduced).toContain("animation: none");
    expect(reduced).toContain(".brand-orb[data-orb=\"1\"]");
    expect(reduced).toContain(".brand-orb[data-orb=\"4\"]");
    expect(reduced).toContain(".brand-orb-mark");
    expect(reduced).toContain('.brand-orbs .brand-orb[data-orb="1"]');
  });

  it("outlines keyboard focus with the accent ring", () => {
    const focus = cssBlock(css, ":focus-visible {");
    expect(focus).toContain("outline: 2px solid var(--accent)");
    expect(focus).toContain("outline-offset: 3px");
  });

  it("paints selection with accent ink", () => {
    const selection = cssBlock(css, "::selection {");
    expect(selection).toContain("background: var(--accent)");
    expect(selection).toContain("color: var(--accent-ink)");
  });

  it("locks glass, search, select, and segmented chrome", () => {
    const glass = cssBlock(css, ".glass {");
    expect(glass).toContain("background: var(--glass)");
    expect(glass).toContain("backdrop-filter: blur(28px) saturate(1.7)");
    const toast = cssBlock(css, ".toast-card {");
    expect(toast).toContain("backdrop-filter: blur(32px) saturate(1.8)");
    expect(toast).toContain("var(--glass)");
    expect(css).toContain('.toast-card[data-tone="ok"]');
    expect(css).toContain('.toast-card[data-tone="error"]');
    expect(cssBlock(css, "@keyframes toast-in {")).toContain("translate3d(24px, -8px, 0)");
    expect(cssBlock(css, "@keyframes toast-out {")).toContain("translate3d(16px, -8px, 0)");
    expect(glass).not.toContain("-webkit-backdrop-filter");
    expect(glass).toContain("inset 0 1px 0 var(--glass-shine)");
    const strong = cssBlock(css, ".glass-strong {");
    expect(strong).toContain("backdrop-filter: blur(36px) saturate(1.8)");
    expect(strong).not.toContain("-webkit-backdrop-filter");
    const search = cssBlock(css, ".search-field {");
    expect(search).toContain("border-radius: 999px");
    expect(search).toContain("font-size: 0.9rem");
    expect(cssBlock(css, ".search-field::placeholder {")).toContain("color: var(--muted)");
    const select = cssBlock(css, ".tool-select {");
    expect(select).toContain("min-width: 8.5rem");
    expect(select).toContain("border-radius: 999px");
    const seg = cssBlock(css, ".seg {");
    expect(seg).toContain("gap: 2px");
    expect(seg).toContain("padding: 3px");
    expect(seg).toContain("border-radius: 999px");
    expect(cssBlock(css, ".seg-accent button[aria-selected=\"true\"],")).toContain(
      "background: var(--accent)",
    );
  });

  it("keeps wallet-stack overlap, badges, and kind-loan on down", () => {
    const stack = cssBlock(css, ".wallet-stack {");
    expect(stack).toContain("display: inline-flex");
    expect(cssBlock(css, ".wallet-stack img,")).toContain("margin-left: -6px");
    expect(cssBlock(css, ".wallet-stack img,")).toContain("border-radius: 999px");
    expect(cssBlock(css, ".badge {")).toContain("padding-block: 0.42em 0.16em");
    expect(cssBlock(css, ".kind-dot {")).toContain("height: 0.4rem");
    expect(cssBlock(css, ".kind-loan {")).toContain("background: var(--down)");
  });

  it("sizes brand orbs, media shimmer, and drawers", () => {
    expect(cssBlock(css, ".brand-orbs {")).toContain("z-index: 0");
    expect(cssBlock(css, ".brand-orbs {")).toContain("pointer-events: none");
    expect(cssBlock(css, '.brand-orbs[data-desk="guest"] {')).toContain(
      "--desk-tone: var(--accent)",
    );
    expect(cssBlock(css, ".brand-orb[data-orb=\"1\"] {")).toContain("var(--accent)");
    expect(cssBlock(css, ".brand-orb[data-orb=\"2\"] {")).toContain("var(--cardano)");
    expect(cssBlock(css, ".brand-orb[data-orb=\"3\"] {")).toContain("var(--midnight-blob)");
    expect(cssBlock(css, ".brand-orb[data-orb=\"4\"] {")).toContain("var(--muted)");
    expect(cssBlock(css, ".brand-orbs[data-desk=\"cardano\"] {")).toContain(
      "--desk-tone: var(--cardano)",
    );
    expect(cssBlock(css, ".brand-orbs[data-desk=\"cardano\"] {")).toContain(
      "--desk-mark: url(\"/brands/chains/cardano.svg\")",
    );
    expect(cssBlock(css, ".brand-orbs[data-desk=\"midnight\"] {")).toContain(
      "--desk-tone: var(--midnight-blob)",
    );
    expect(cssBlock(css, ".brand-orbs[data-desk=\"midnight\"] {")).toContain(
      "--desk-mark: url(\"/brands/chains/midnight.svg\")",
    );
    expect(css).toContain('.brand-orbs .brand-orb[data-orb="2"]');
    expect(css).toContain('.brand-orbs .brand-orb[data-orb="3"]');
    expect(css).not.toContain("@keyframes orb-tint");
    expect(cssBlock(css, ".brand-orb {")).toContain("animation: orb-morph");
    expect(cssBlock(css, ".brand-orb-mark {")).toContain("mask-image: var(--desk-mark)");
    expect(css).toContain(".brand-orbs:not([data-desk=\"guest\"]) .brand-orb-mark[data-mark=\"1\"]");
    expect(css).toContain(".brand-orbs:not([data-desk=\"guest\"]) .brand-orb-mark[data-mark=\"2\"]");
    expect(css).not.toContain('.brand-orbs[data-desk="guest"] .brand-orb-mark');
    expect(css).toContain('url("/brands/chains/cardano.svg")');
    expect(css).toContain('url("/brands/chains/midnight.svg")');
    expect(css).toContain("@media (min-width: 1280px)");
    expect(css).toContain('.brand-orbs .brand-orb[data-orb="2"] {\n    opacity: 1;');
    expect(cssBlock(css, ".media-skeleton {")).toContain("var(--midnight-blob)");
    expect(cssBlock(css, ".media-skeleton {")).toContain("var(--accent)");
    expect(cssBlock(css, ".media-skeleton {")).toContain("var(--cardano)");
    expect(cssBlock(css, ".site-content {")).toContain("z-index: 1");
    expect(cssBlock(css, ".drawer-scrim,")).toContain("position: fixed");
    expect(cssBlock(css, ".pro-tag {")).toContain("height: 1.2rem");
    expect(cssBlock(css, ".card-hover:hover {")).toContain("translateY(-3px) scale(1.01)");
    expect(cssBlock(css, ".media-zoom {")).toContain("overflow: hidden");
  });

  it("keeps base type, scrollbars, and theme color-scheme", () => {
    expect(css).toMatch(/html \{\s*color-scheme: light/);
    expect(css).toMatch(/html\.dark \{\s*color-scheme: dark/);
    expect(css).toMatch(/\nbody \{\n  background-color: var\(--background\);/);
    expect(css).toContain("letter-spacing: -0.011em");
    expect(cssBlock(css, "*::-webkit-scrollbar {")).toContain("width: var(--scrollbar-size)");
    expect(cssBlock(css, "*::-webkit-scrollbar-thumb {")).toContain("border-radius: 999px");
    expect(cssBlock(css, "*::-webkit-scrollbar-corner,")).toContain("display: none");
    expect(cssBlock(css, "a {")).toContain("text-decoration: none");
    expect(css).toMatch(/\n  button \{\n    cursor: pointer/);
  });
});
