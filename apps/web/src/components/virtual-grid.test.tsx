import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { VirtualGrid, VirtualList } from "./virtual-grid";

afterEach(cleanup);

describe("VirtualGrid", () => {
  it("mounts a short window of cells, not the full catalog", () => {
    const items = Array.from({ length: 200 }, (_, i) => ({ id: `${i}`, title: `Item ${i}` }));
    render(
      <VirtualGrid
        items={items}
        getKey={(item) => item.id}
        estimateRowHeight={80}
        columns={{ min: 2, mid: 2, max: 2 }}
        height="240px"
        render={(item) => <p>{item.title}</p>}
      />,
    );
    const grid = screen.getByTestId("virtual-grid");
    const mounted = Number(grid.getAttribute("data-mounted"));
    expect(Number(grid.getAttribute("data-total"))).toBe(200);
    expect(mounted).toBeGreaterThan(0);
    expect(mounted).toBeLessThan(40);
    expect(screen.getByText("Item 0")).toBeInTheDocument();
    expect(screen.queryByText("Item 199")).not.toBeInTheDocument();
  });
});

describe("VirtualList", () => {
  it("unmounts rows outside the viewport", () => {
    const items = Array.from({ length: 100 }, (_, i) => ({ id: `${i}`, title: `Row ${i}` }));
    render(
      <VirtualList
        items={items}
        getKey={(item) => item.id}
        estimateRowHeight={72}
        height="240px"
        render={(item) => <p>{item.title}</p>}
      />,
    );
    const list = screen.getByTestId("virtual-list");
    const mounted = Number(list.getAttribute("data-mounted"));
    expect(Number(list.getAttribute("data-total"))).toBe(100);
    expect(mounted).toBeGreaterThan(0);
    expect(mounted).toBeLessThan(25);
    expect(screen.getByText("Row 0")).toBeInTheDocument();
    expect(screen.queryByText("Row 99")).not.toBeInTheDocument();
  });
});
