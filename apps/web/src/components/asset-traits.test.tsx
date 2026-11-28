import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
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
    expect(screen.getByText("超長值".repeat(40), { selector: ".truncate" })).toHaveClass("truncate");
  });

  it("falls back to a sliced policy when there are no traits", () => {
    render(<AssetTraits policyId={"abcdef12" + "0".repeat(48)} />);
    expect(screen.getByText("Policy")).toBeInTheDocument();
    expect(screen.getByText("abcdef12…")).toHaveClass("truncate");
    expect(screen.getByRole("button", { name: "Copy Policy" })).toBeInTheDocument();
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
      expect(screen.getAllByText("Traits")).toHaveLength(2);
      expect(screen.getByText("Animal", { selector: ".truncate" })).toBeInTheDocument();
      expect(screen.getByText("Blue", { selector: ".truncate" })).toBeInTheDocument();
      expect(screen.getByText("Helmet", { selector: ".truncate" })).toBeInTheDocument();
      expect(error).not.toHaveBeenCalled();
    } finally {
      error.mockRestore();
    }
  });

  it("shows the leaf of a long custom key as its label and keeps the full key in the tooltip", () => {
    const trait = "custom.nested.".repeat(20);
    const value = "<script>not markup</script>".repeat(10);
    render(<AssetTraits traits={[{ trait, value }]} />);
    const label = screen.getByText("Nested");
    expect(screen.getByText(value, { selector: ".truncate" })).toBeInTheDocument();
    expect(label).toHaveAttribute("title", trait);
    expect(label).toHaveClass("truncate");
    expect(label.parentElement).toHaveClass("min-w-0");
    expect(screen.getByTestId("asset-traits").querySelector("script")).toBeNull();
  });

  it("strips flattened path prefixes, title-cases labels and hides None or empty rows", () => {
    render(<AssetTraits policyId={"abcdef12" + "0".repeat(48)} traits={[
      { trait: "ARTIST", value: "OREOREORE" },
      { trait: "LINKS[0].DISCORD", value: "ore-nft.com/Discord" },
      { trait: "TRAITS[0].ALIEN", value: "None" },
      { trait: "TRAITS[0].ARTEFACTS", value: "none" },
      { trait: "TRAITS[0].ARTIFICIAL MATERIAL", value: "Plastic" },
      { trait: "TRAITS[0].BACKGROUND", value: "" },
    ]} />);
    const cards = within(screen.getByTestId("asset-traits")).getAllByText(/^(Artist|Discord|Artificial Material)$/);
    expect(cards.map((card) => card.textContent)).toEqual(["Artist", "Discord", "Artificial Material"]);
    expect(screen.getByText("Discord")).toHaveAttribute("title", "LINKS[0].DISCORD");
    for (const hidden of ["Alien", "Artefacts", "Background", "None", "Policy"]) expect(screen.queryByText(hidden)).toBeNull();
    expect(screen.getByTestId("asset-traits")).not.toHaveTextContent(/\[0\]|TRAITS|LINKS/);
  });

  it("falls back to the policy row when every attribute is empty", () => {
    render(<AssetTraits policyId={"abcdef12" + "0".repeat(48)} traits={[{ trait: "TRAITS[0].ALIEN", value: "None" }]} />);
    expect(screen.getByText("Policy")).toBeInTheDocument();
    expect(screen.queryByText("Alien")).toBeNull();
  });
});
