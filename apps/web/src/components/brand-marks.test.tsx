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
  it("renders theme-aware masked chain marks", () => {
    const { rerender, container } = render(<ChainMark chain="cardano" />);
    const cardano = container.querySelector(".chain-mark");
    expect(cardano).toHaveAttribute("data-chain", "cardano");
    expect(cardano).toHaveClass("h-3.5", "w-3.5");
    rerender(<ChainMark chain="midnight" className="h-4 w-4" />);
    expect(container.querySelector(".chain-mark")).toHaveAttribute("data-chain", "midnight");
    expect(container.querySelector(".chain-mark")).toHaveClass("h-4", "w-4");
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
    expect(container.querySelector("svg")).toHaveClass("lucide-wallet");
    rerender(<XGlyph />);
    expect(container.querySelector("path")).toHaveAttribute("fill", "currentColor");
  });
});
