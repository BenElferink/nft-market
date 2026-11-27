import { afterEach, describe, expect, it, vi } from "vitest";
import Link from "next/link";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { AssetCard, AssetCardPrice } from "./asset-card";

afterEach(cleanup);
const href = "/asset/cardano/aaaa41";

describe("shared asset card", () => {
  it("keeps a historical record as one native link with all visible context", () => {
    render(<AssetCard href={href} linkWholeCard title="Orbit #1" mediaSeed="aaaa41" badge="Sold" subtitle="Orbit" aside="Aggro" quote={<AssetCardPrice label="Sold for" age="2m ago" amount="123456789" />} />);
    const link = screen.getByRole("link");
    expect(link).toHaveAttribute("href", href);
    expect(link).toHaveAttribute("data-asset-card", "true");
    expect(link).toHaveAccessibleName(/Sold.*Orbit #1.*Orbit.*Aggro.*Sold for.*2m ago.*₳123\.456789/);
    expect(link.querySelector("a, button, input")).toBeNull();
    expect(screen.getByRole("img", { name: "Orbit #1" })).toHaveAttribute("src", "/art/token.svg");
  });

  it("keeps asset and collection navigation separate from actionable controls", () => {
    const buy = vi.fn();
    render(<AssetCard href={href} title="Orbit #1" mediaSeed="aaaa41" subtitle={<Link href="/collections/cardano/aaaa">Orbit</Link>} actions={<button onClick={buy}>Buy</button>} />);
    const card = screen.getByRole("article");
    expect(card).toHaveAttribute("data-asset-card", "true");
    expect(screen.getByRole("link", { name: "View Orbit #1" })).toHaveAttribute("href", href);
    expect(screen.getByRole("link", { name: "Orbit #1", exact: true })).toHaveAttribute("href", href);
    expect(screen.getByRole("link", { name: "Orbit", exact: true })).toHaveAttribute("href", "/collections/cardano/aaaa");
    expect(card.querySelector("a a, a button, a input, button a")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Buy" }));
    expect(buy).toHaveBeenCalledOnce();
  });

  it("renders a record with no canonical identity without inventing navigation", () => {
    render(<AssetCard title="Unknown asset" mediaSeed="unknown" linkWholeCard badge="Unlisted" />);
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
    expect(screen.getByRole("article")).toHaveTextContent("Unlisted");
  });

  it("keeps long and untrusted catalog titles as text with full hover text", () => {
    const title = '<img onerror="alert(1)">' + "Long artwork ".repeat(12).trimEnd();
    render(<AssetCard title={title} mediaSeed="text" href={href} />);
    expect(screen.getByRole("link", { name: title, exact: true })).toHaveAttribute("title", title);
    expect(document.querySelector("[onerror]")).toBeNull();
  });
});

describe("shared card layout", () => {
  it("puts the badge beside the names, fields above the price and actions beside it", () => {
    render(<AssetCard title="Orbit #1" mediaSeed="aaaa41" aside={<span>Venue</span>} fields={<input aria-label="Price" />} quote={<AssetCardPrice label="Current ask" age="2m ago" amount="1000000" />} actions={<button>Buy</button>} />);
    expect(screen.getByText("Venue").parentElement!.previousElementSibling).toHaveTextContent("Orbit #1");
    const row = screen.getByRole("button", { name: "Buy" }).parentElement!;
    expect(row).toHaveTextContent("Current ask · 2m ago₳1");
    expect(row).toHaveClass("flex-wrap", "justify-between");
    expect(screen.getByRole("textbox").nextElementSibling).toBe(row);
  });

  it("adds no price block or action row to a card that has neither", () => {
    const Nothing = () => null;
    render(<AssetCard title="Orbit #1" mediaSeed="aaaa41" actions={<Nothing />} />);
    expect(screen.getByRole("article").querySelector(".empty\\:hidden")).toBeEmptyDOMElement();
  });

  it("keeps a priceless record to its label", () => {
    render(<AssetCardPrice label="Listing removed" age="2m ago" amount={null} amountTestId="amount" />);
    expect(screen.queryByTestId("amount")).not.toBeInTheDocument();
    expect(screen.queryByText("—")).not.toBeInTheDocument();
  });
});

describe("shared exact asset quote", () => {
  it.each([
    ["1", "₳0.000001"], ["123456789", "₳123.456789"], ["1200000000", "₳1200"],
    ["9007199254740993", "₳9007199254.740993"],
  ])("keeps every lovelace of %s", (amount, expected) => {
    render(<AssetCardPrice label="Current ask" amount={amount} />);
    expect(screen.getByText(expected)).toBeInTheDocument();
  });
  it("retains chain identity and exact previous prices", () => {
    render(<AssetCardPrice label="Updated to" amount="123456789" previous="9999999999999999" chain="midnight" />);
    expect(screen.getByText("◆123.456789")).toBeInTheDocument();
    expect(screen.getByText("◆9999999999.999999").tagName).toBe("S");
    expect(screen.getByText("Previously")).toHaveClass("sr-only");
  });
  it.each([undefined, "bad", "-1", "1.2"])("does not turn malformed or absent amounts into an ask: %s", (amount) => {
    render(<AssetCardPrice label="No current ask" amount={amount} previous="bad" />);
    expect(screen.getByText("—")).toBeInTheDocument();
    expect(screen.queryByText(/^₳/)).not.toBeInTheDocument();
    expect(document.querySelector("s")).toBeNull();
  });
});
