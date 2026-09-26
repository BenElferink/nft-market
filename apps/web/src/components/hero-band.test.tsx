import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { HeroBand } from "./hero-band";

const originalGetContext = HTMLCanvasElement.prototype.getContext;

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  HTMLCanvasElement.prototype.getContext = originalGetContext;
});

describe("HeroBand", () => {
  it("keeps copy in a left column and the nexus on a 30rem stage", () => {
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

    const { container } = render(
      <HeroBand>
        <h1>One feed.</h1>
      </HeroBand>,
    );
    const section = container.querySelector("section");
    expect(section).toHaveClass("min-h-[30rem]", "lg:min-h-[52rem]");
    expect(container.querySelector(".hero-stage")).toHaveClass(
      "h-[30rem]",
      "-mx-4",
      "w-[calc(100%+2rem)]",
      "lg:w-[76%]",
    );
    expect(screen.getByRole("heading", { name: "One feed." }).parentElement).toHaveClass(
      "lg:w-[28%]",
    );
    expect(screen.getByTestId("hero-nexus")).toBeInTheDocument();
  });
});
