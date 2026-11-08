import { afterEach, describe, expect, it, vi } from "vitest";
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
    expect(screen.getByText("超長值".repeat(40))).toHaveClass("truncate");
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

  it("renders repeated generic trait labels without ambiguous row keys", () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    try {
      render(<AssetTraits traits={[
        { trait: "type", value: "Animal" },
        { trait: "traits", value: "Blue" },
        { trait: "traits", value: "Helmet" },
        { trait: "a-b", value: "c" },
        { trait: "a", value: "b-c" },
      ]} />);
      expect(screen.getAllByText("traits")).toHaveLength(2);
      expect(screen.getByText("Animal")).toBeInTheDocument();
      expect(screen.getByText("Blue")).toBeInTheDocument();
      expect(screen.getByText("Helmet")).toBeInTheDocument();
      expect(error).not.toHaveBeenCalled();
    } finally {
      error.mockRestore();
    }
  });

  it("keeps complete custom labels and values available without widening cards", () => {
    const trait = "custom.nested.".repeat(20);
    const value = "<script>not markup</script>".repeat(10);
    render(<AssetTraits traits={[{ trait, value }]} />);
    const label = screen.getByText(trait);
    const text = screen.getByText(value);
    expect(label).toHaveAttribute("title", trait);
    expect(text).toHaveAttribute("title", value);
    expect(label).toHaveClass("truncate");
    expect(label.parentElement).toHaveClass("min-w-0");
    expect(screen.getByTestId("asset-traits").querySelector("script")).toBeNull();
  });
});
