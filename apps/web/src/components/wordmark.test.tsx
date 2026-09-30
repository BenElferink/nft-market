import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { SiteActions, Wordmark } from "./wordmark";

afterEach(cleanup);

describe("Wordmark", () => {
  it("shows Aggro with a PRO tag", () => {
    render(<Wordmark />);
    expect(screen.getByText("Aggro")).toBeInTheDocument();
    expect(screen.getByText("PRO")).toBeInTheDocument();
  });
});

describe("SiteActions", () => {
  it("keeps buy sell offer as one phrase", () => {
    const { container } = render(<SiteActions />);
    expect(container.textContent).toBe("Buy • Sell • Offer • only on Aggro");
  });

  it("matches activity tones: buy up, sell down, offer accent", () => {
    render(<SiteActions />);
    expect(screen.getByText("Buy")).toHaveClass("text-up");
    expect(screen.getByText("Sell")).toHaveClass("text-down");
    expect(screen.getByText("Offer")).toHaveClass("text-accent");
  });

  it("can omit the only-on-Aggro suffix", () => {
    const { container } = render(<SiteActions showSuffix={false} />);
    expect(container.textContent).toBe("Buy • Sell • Offer");
  });
});
