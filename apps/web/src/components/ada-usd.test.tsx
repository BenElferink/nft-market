import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { AdaUsdProvider, UsdHint } from "./ada-usd";

afterEach(cleanup);

describe("UsdHint", () => {
  it("renders a muted dollar hint when a rate is available", () => {
    render(
      <AdaUsdProvider initialUsdPerAda={0.5}>
        <UsdHint lovelace="42000000" />
      </AdaUsdProvider>,
    );
    const hint = screen.getByTestId("usd-hint");
    expect(hint).toHaveTextContent("($21.00)");
    expect(hint).toHaveClass("text-muted");
  });

  it("hides when there is no rate or no amount", () => {
    const { rerender } = render(<UsdHint lovelace="42000000" />);
    expect(screen.queryByTestId("usd-hint")).not.toBeInTheDocument();
    rerender(
      <AdaUsdProvider initialUsdPerAda={0.5}>
        <UsdHint lovelace="0" />
      </AdaUsdProvider>,
    );
    expect(screen.queryByTestId("usd-hint")).not.toBeInTheDocument();
  });

  it("sizes the hint and formats dust as <$0.01", () => {
    render(
      <AdaUsdProvider initialUsdPerAda={0.5}>
        <UsdHint lovelace="1" size="lg" />
        <UsdHint lovelace="42000000" size="sm" />
      </AdaUsdProvider>,
    );
    const hints = screen.getAllByTestId("usd-hint");
    expect(hints[0]).toHaveTextContent("(<$0.01)");
    expect(hints[0]).toHaveClass("text-sm", "whitespace-nowrap", "tabular");
    expect(hints[1]).toHaveTextContent("($21.00)");
    expect(hints[1]).toHaveClass("text-[10px]");
  });

  it("hides junk lovelace instead of throwing", () => {
    render(
      <AdaUsdProvider initialUsdPerAda={0.5}>
        <UsdHint lovelace="nope" />
      </AdaUsdProvider>,
    );
    expect(screen.queryByTestId("usd-hint")).not.toBeInTheDocument();
  });
});
