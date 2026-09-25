import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { AssetTraits } from "./asset-traits";

afterEach(cleanup);

describe("AssetTraits", () => {
  it("truncates long values in two glass columns", () => {
    render(
      <AssetTraits
        description="A scout."
        traits={[{ trait: "Class", value: "超長值".repeat(40) }]}
      />,
    );
    const section = screen.getByTestId("asset-traits");
    expect(section.querySelector(".grid")).toHaveClass("grid-cols-2");
    expect(screen.getByText("Class")).toHaveClass("uppercase", "text-muted");
    expect(section.querySelector(".truncate")).toHaveTextContent("超長值");
  });

  it("falls back to a sliced policy when there are no traits", () => {
    render(<AssetTraits policyId={"abcdef12" + "0".repeat(48)} />);
    expect(screen.getByText("Policy")).toBeInTheDocument();
    expect(screen.getByText("abcdef12…")).toHaveClass("truncate");
  });

  it("shows a quiet empty copy when there is nothing on-chain", () => {
    render(<AssetTraits />);
    expect(screen.getByText("No on-chain attributes for this asset.")).toHaveClass("text-muted");
  });
});
