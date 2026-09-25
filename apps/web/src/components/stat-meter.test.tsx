import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { StatMeter } from "./stat-meter";

afterEach(cleanup);

describe("StatMeter", () => {
  it("clamps junk ratios and tints the fill", () => {
    const { rerender, container } = render(<StatMeter label="Fill" ratio={0.42} />);
    expect(screen.getByText("42%")).toBeInTheDocument();
    expect(container.querySelector(".bg-accent")).toHaveStyle({ width: "42%" });

    rerender(<StatMeter label="Fill" ratio={1.8} tone="up" />);
    expect(screen.getByText("100%")).toBeInTheDocument();
    expect(container.querySelector(".bg-up")).toHaveStyle({ width: "100%" });

    rerender(<StatMeter label="Fill" ratio={-4} tone="down" />);
    expect(screen.getByText("0%")).toBeInTheDocument();
    expect(container.querySelector(".bg-down")).toHaveStyle({ width: "0%" });

    rerender(<StatMeter label="Fill" ratio={Number.NaN} />);
    expect(screen.getByText("0%")).toBeInTheDocument();
  });
});
