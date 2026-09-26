import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render } from "@testing-library/react";
import {
  AggroGlyph,
  BurgerGlyph,
  CartGlyph,
  ChainMark,
  LockGlyph,
  UnlockGlyph,
  WalletGlyphMark,
  XGlyph,
} from "./brand-marks";

afterEach(cleanup);

describe("brand marks", () => {
  it("points each chain mark at the local SVG", () => {
    const { rerender, container } = render(<ChainMark chain="cardano" />);
    expect(container.querySelector("img")).toHaveAttribute("src", "/brands/chains/cardano.svg");
    expect(container.querySelector("img")).toHaveAttribute("alt", "");
    rerender(<ChainMark chain="bitcoin" />);
    expect(container.querySelector("img")).toHaveAttribute("src", "/brands/chains/bitcoin.svg");
    rerender(<ChainMark chain="dogecoin" />);
    expect(container.querySelector("img")).toHaveAttribute("src", "/brands/chains/dogecoin.svg");
  });

  it("freezes the Aggro glyph and keeps lock/cart/wallet/X on a 24 viewBox", () => {
    const { container, rerender } = render(<AggroGlyph />);
    expect(container.querySelector("[data-testid=aggro-mark] .aggro-mark-orbit")).toBeNull();
    rerender(<LockGlyph />);
    expect(container.querySelector("svg")).toHaveAttribute("viewBox", "0 0 24 24");
    rerender(<UnlockGlyph />);
    expect(container.querySelector("svg")).toHaveAttribute("viewBox", "0 0 24 24");
    rerender(<BurgerGlyph />);
    expect(container.querySelector("svg")).toHaveAttribute("viewBox", "0 0 24 24");
    rerender(<CartGlyph />);
    expect(container.querySelector("svg")).toHaveAttribute("aria-hidden", "true");
    rerender(<WalletGlyphMark />);
    expect(container.querySelector("circle")).toBeTruthy();
    rerender(<XGlyph />);
    expect(container.querySelector("path")).toHaveAttribute("fill", "currentColor");
  });
});
