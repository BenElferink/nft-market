import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, render, screen } from "@testing-library/react";
import { remainingViewportHeight } from "./viewport-fill-height";
import { VirtualGrid } from "@/components/virtual-grid";
import { ActivityFeed } from "@/components/activity-feed";

afterEach(() => {
  cleanup();
  document.body.replaceChildren();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("viewport fill sizing", () => {
  it("uses the viewport independently of the downstream footer and scroller size", () => {
    const main = document.createElement("main");
    main.style.paddingBottom = "32px";
    const grid = document.createElement("div");
    const footer = document.createElement("footer");
    main.append(grid);
    document.body.append(main, footer);
    vi.spyOn(window, "innerHeight", "get").mockReturnValue(900);
    vi.spyOn(grid, "getBoundingClientRect").mockReturnValue({ top: 200 } as DOMRect);
    const footerBox = vi.spyOn(footer, "getBoundingClientRect");
    footerBox.mockReturnValue({ top: 1000 } as DOMRect);
    expect(remainingViewportHeight(grid)).toBe(668);
    footerBox.mockReturnValue({ top: 4000 } as DOMRect);
    expect(remainingViewportHeight(grid)).toBe(668);
    main.remove();
    footer.remove();
  });

  it("keeps a minimum usable height below the fold and ignores document scrolling", () => {
    const grid = document.createElement("div");
    vi.spyOn(window, "innerHeight", "get").mockReturnValue(720);
    const box = vi.spyOn(grid, "getBoundingClientRect");
    box.mockReturnValue({ top: 900 } as DOMRect);
    expect(remainingViewportHeight(grid)).toBe(240);
    box.mockReturnValue({ top: 200 } as DOMRect);
    const before = remainingViewportHeight(grid);
    vi.spyOn(window, "scrollY", "get").mockReturnValue(150);
    box.mockReturnValue({ top: 50 } as DOMRect);
    expect(remainingViewportHeight(grid)).toBe(before);
  });

  it("uses the same bounded viewport height for the activity explorer", () => {
    vi.spyOn(window, "innerHeight", "get").mockReturnValue(900);
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      return { top: this.tagName === "FOOTER" ? 4000 : 200 } as DOMRect;
    });
    render(<><main style={{ paddingBottom: 32 }}><ActivityFeed events={[]} fill /></main><footer /></>);
    expect(screen.getByTestId("activity-feed")).toHaveStyle({ height: "668px" });
  });

  it("measures and observes a grid when search results return after an empty render", () => {
    const observe = vi.fn();
    vi.stubGlobal("ResizeObserver", class {
      observe = observe;
      disconnect() {}
      unobserve() {}
    });
    const props = {
      getKey: (item: string) => item,
      render: (item: string) => <p>{item}</p>,
      estimateRowHeight: 80,
      fill: true,
      empty: <p>No results</p>,
    };
    const { rerender } = render(<VirtualGrid {...props} items={[]} />);
    vi.spyOn(window, "innerHeight", "get").mockReturnValue(900);
    rerender(<VirtualGrid {...props} items={["returned"]} />);
    const grid = screen.getByTestId("virtual-grid");
    expect(observe).toHaveBeenCalledWith(grid);
    expect(grid).toHaveStyle({ height: "876px" });
    rerender(<VirtualGrid {...props} items={[]} />);
    vi.spyOn(window, "innerHeight", "get").mockReturnValue(700);
    act(() => window.dispatchEvent(new Event("resize")));
    rerender(<VirtualGrid {...props} items={["returned again"]} />);
    expect(screen.getByTestId("virtual-grid")).toHaveStyle({ height: "676px" });
  });
});
