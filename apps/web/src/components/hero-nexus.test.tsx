import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { HeroNexus } from "./hero-nexus";
import { MockWalletSession } from "./wallet-session";

const originalGetContext = HTMLCanvasElement.prototype.getContext;

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  HTMLCanvasElement.prototype.getContext = originalGetContext;
});

function stubCanvas() {
  vi.stubGlobal(
    "matchMedia",
    (query: string) =>
      ({
        matches: query.includes("prefers-reduced-motion: reduce"),
        media: query,
        addEventListener: () => {},
        removeEventListener: () => {},
        addListener: () => {},
        removeListener: () => {},
        dispatchEvent: () => false,
      }) as MediaQueryList,
  );
  class FakeObserver {
    observe() {}
    disconnect() {}
    unobserve() {}
  }
  vi.stubGlobal("ResizeObserver", FakeObserver);
  vi.stubGlobal("IntersectionObserver", FakeObserver);
  vi.stubGlobal("MutationObserver", FakeObserver);
  HTMLCanvasElement.prototype.getContext = () => null;
}

describe("HeroNexus", () => {
  it("renders the aggregator canvas without a live caption", () => {
    stubCanvas();
    render(<HeroNexus />);
    expect(screen.getByTestId("hero-nexus")).toBeInTheDocument();
    expect(screen.getByTestId("hero-nexus").querySelector("canvas")).toBeInTheDocument();
    expect(screen.queryByTestId("hero-nexus-live")).not.toBeInTheDocument();
    expect(
      screen.getByText(/compact unknown desks orbit midnight, cardano, and future layers until a wallet connects/i),
    ).toBeInTheDocument();
  });

  it("names the connected chain’s venues in the caption", () => {
    stubCanvas();
    render(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <HeroNexus />
      </MockWalletSession>,
    );
    expect(
      screen.getByText(/cardano venues trade through it/i),
    ).toBeInTheDocument();
    expect(screen.getByText(/midnight and future layers stay compact/i)).toBeInTheDocument();
  });
});
