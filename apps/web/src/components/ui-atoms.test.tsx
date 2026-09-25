import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import {
  AssetKindBadge,
  ChainBadge,
  ListingBadges,
  VenueBadge,
} from "./venue-badge";
import { PageIntro } from "./page-intro";
import { AggroMark, ProTag, SiteActions, Wordmark } from "./wordmark";
import { TruncatedAddress } from "./truncated-address";
import { VENUE_LABEL, type Venue } from "@aggro/types";

afterEach(cleanup);

const VENUES = Object.keys(VENUE_LABEL) as Venue[];

describe("VenueBadge", () => {
  it("renders every live desk label as the same neutral chip as asset kind", () => {
    const { rerender } = render(<VenueBadge venue="aggro" />);
    for (const venue of VENUES) {
      rerender(<VenueBadge venue={venue} />);
      const badge = screen.getByTestId("venue-badge");
      expect(badge).toHaveAttribute("data-venue", venue);
      expect(badge).toHaveTextContent(VENUE_LABEL[venue]);
      expect(badge).toHaveClass("chip");
      expect(badge).not.toHaveClass("chip-cardano");
      expect(badge).not.toHaveClass("chip-bitcoin");
      expect(badge).not.toHaveClass("chip-dogecoin");
      expect(badge.querySelector("img")).toBeNull();
    }
    expect(VENUE_LABEL["jpg-v2"]).toBe(VENUE_LABEL["jpg-v3"]);
  });
});

describe("AssetKindBadge", () => {
  it("badges NFT, token, and burned with a neutral chip", () => {
    const { rerender } = render(<AssetKindBadge />);
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute("data-kind", "nft");
    expect(screen.getByTestId("asset-kind-badge")).toHaveTextContent("NFT");
    expect(screen.getByTestId("asset-kind-badge")).toHaveClass("chip");
    expect(screen.getByTestId("asset-kind-badge")).not.toHaveClass("chip-cardano");
    expect(screen.getByTestId("asset-kind-badge")).not.toHaveClass("chip-down");

    rerender(<AssetKindBadge quantity="1" />);
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute("data-kind", "nft");

    rerender(<AssetKindBadge quantity="2" />);
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute("data-kind", "token");
    expect(screen.getByTestId("asset-kind-badge")).toHaveClass("chip");
    expect(screen.getByTestId("asset-kind-badge")).not.toHaveClass("chip-cardano");
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute("title", "Quantity 2");

    rerender(<AssetKindBadge quantity="1000000" />);
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute("data-kind", "token");
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute(
      "title",
      "Quantity 1000000",
    );

    rerender(<AssetKindBadge quantity="0" />);
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute("data-kind", "burned");
    expect(screen.getByTestId("asset-kind-badge")).toHaveClass("chip");
    expect(screen.getByTestId("asset-kind-badge")).not.toHaveClass("chip-down");
    expect(screen.getByTestId("asset-kind-badge")).toHaveTextContent("Burned");
    expect(screen.getByTestId("asset-kind-badge")).not.toHaveAttribute("title");

    rerender(<AssetKindBadge quantity="-3" />);
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute("data-kind", "burned");

    rerender(<AssetKindBadge quantity="not-a-number" />);
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute("data-kind", "burned");
  });
});

describe("ChainBadge", () => {
  it("paints the chain SVG and label for Cardano, Bitcoin, and Dogecoin", () => {
    const { rerender } = render(<ChainBadge />);
    expect(screen.getByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.getByTestId("chain-badge")).toHaveTextContent("Cardano");
    expect(screen.getByTestId("chain-badge")).toHaveClass("chip", "chip-cardano");
    expect(screen.getByTestId("chain-badge").querySelector("img")).toHaveAttribute(
      "src",
      "/brands/chains/cardano.svg",
    );

    rerender(<ChainBadge chain="bitcoin" />);
    expect(screen.getByTestId("chain-badge")).toHaveAttribute("data-chain", "bitcoin");
    expect(screen.getByTestId("chain-badge")).toHaveTextContent("Bitcoin");
    expect(screen.getByTestId("chain-badge")).toHaveClass("chip-bitcoin");
    expect(screen.getByTestId("chain-badge").querySelector("img")).toHaveAttribute(
      "src",
      "/brands/chains/bitcoin.svg",
    );

    rerender(<ChainBadge chain="dogecoin" />);
    expect(screen.getByTestId("chain-badge")).toHaveAttribute("data-chain", "dogecoin");
    expect(screen.getByTestId("chain-badge")).toHaveClass("chip-dogecoin");
    expect(screen.getByTestId("chain-badge").querySelector("img")).toHaveAttribute(
      "src",
      "/brands/chains/dogecoin.svg",
    );
  });
});

describe("ListingBadges", () => {
  it("stacks chain, venue, then kind", () => {
    render(<ListingBadges venue="tokhun" quantity="1" />);
    const row = screen.getByTestId("listing-badges");
    expect(row).toHaveClass("flex", "flex-wrap");
    expect(row).not.toHaveAttribute("data-stacked");
    const kids = [...row.children];
    expect(kids[0]).toHaveAttribute("data-testid", "chain-badge");
    expect(kids[0]).toHaveAttribute("data-chain", "cardano");
    expect(kids[0]).toHaveClass("chip", "chip-cardano");
    expect(kids[1]).toHaveAttribute("data-testid", "venue-badge");
    expect(kids[1]).toHaveClass("chip");
    expect(kids[1]).not.toHaveClass("chip-cardano");
    expect(kids[2]).toHaveAttribute("data-testid", "asset-kind-badge");
    expect(kids[2]).toHaveClass("chip");
    expect(kids[2]).not.toHaveClass("chip-cardano");
  });

  it("can stack down the top-right of a card", () => {
    render(<ListingBadges venue="tokhun" quantity="1" stacked />);
    const stack = screen.getByTestId("listing-badges");
    expect(stack).toHaveAttribute("data-stacked", "true");
    expect(stack).toHaveClass("flex-col", "items-end");
    expect(stack).not.toHaveClass("flex-wrap");
  });

  it("can omit the chain badge", () => {
    render(<ListingBadges venue="tokhun" quantity="1" showChain={false} />);
    const kids = [...screen.getByTestId("listing-badges").children];
    expect(kids[0]).toHaveAttribute("data-testid", "venue-badge");
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
  });
});

describe("PageIntro", () => {
  it("uses the accent kicker and can omit it", () => {
    const { rerender } = render(
      <PageIntro kicker="Catalog" title="Collections">
        Browse desks.
      </PageIntro>,
    );
    expect(screen.getByText("Catalog")).toHaveClass("text-accent", "uppercase", "text-[11px]");
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Collections");
    expect(screen.getByText("Browse desks.")).toHaveClass("text-muted");

    rerender(<PageIntro title="Inventory" badge={<span data-testid="intro-badge">Cardano</span>} />);
    expect(screen.queryByText("Catalog")).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("Inventory");
    expect(screen.getByTestId("intro-badge")).toHaveTextContent("Cardano");
  });

  it("does not wrap a title that is only punctuation", () => {
    render(<PageIntro title="…" />);
    expect(screen.getByRole("heading", { level: 1 })).toHaveTextContent("…");
  });
});

describe("Wordmark", () => {
  it("pairs the crest with Aggro and a PRO tag", () => {
    render(<Wordmark />);
    expect(screen.getByTestId("aggro-mark")).toHaveAttribute("viewBox", "0 0 32 32");
    expect(screen.getByTestId("aggro-mark")).toHaveAttribute("aria-hidden", "true");
    expect(screen.getByText("Aggro")).toHaveClass("text-[17px]", "tracking-[-0.04em]");
    expect(screen.getByTestId("pro-tag")).toHaveTextContent("PRO");
    expect(screen.getByTestId("pro-tag")).toHaveClass("pro-tag");
  });

  it("can freeze the crest animation", () => {
    render(<AggroMark animated={false} />);
    expect(screen.getByTestId("aggro-mark").querySelector(".aggro-mark-orbit")).toBeNull();
    expect(screen.getByTestId("aggro-mark").querySelector(".aggro-mark-core")).toBeNull();
  });

  it("animates the crest by default", () => {
    render(<AggroMark />);
    expect(screen.getByTestId("aggro-mark").querySelector(".aggro-mark-orbit")).toBeTruthy();
    expect(screen.getByTestId("aggro-mark").querySelector(".aggro-mark-core")).toBeTruthy();
  });
});

describe("SiteActions", () => {
  it("keeps buy/sell/offer on up/down/accent with middots", () => {
    const { container } = render(<SiteActions />);
    expect(container.textContent).toBe("Buy • Sell • Offer");
    expect(screen.getByText("Buy")).toHaveClass("text-up");
    expect(screen.getByText("Sell")).toHaveClass("text-down");
    expect(screen.getByText("Offer")).toHaveClass("text-accent");
    expect(container.querySelectorAll(".text-muted")).toHaveLength(2);
  });
});

describe("TruncatedAddress", () => {
  it("keeps strings shorter than 16 characters", () => {
    render(<TruncatedAddress address="addr1q9p9yq4lz8" testId="short" />);
    expect(screen.getByTestId("short")).toHaveTextContent("addr1q9p9yq4lz8");
    expect(screen.getByTestId("short")).toHaveAttribute("href", "/wallet/cardano/addr1q9p9yq4lz8");
  });

  it("truncates a 16-character string as 8…6", () => {
    render(<TruncatedAddress address="1234567890abcdef" testId="edge" />);
    expect(screen.getByTestId("edge")).toHaveTextContent("12345678…abcdef");
  });

  it("exposes the full address on hover and to assistive tech", () => {
    const address = "stake1u9abcde";
    render(<TruncatedAddress address={address} testId="stake" />);
    expect(screen.getByTestId("stake")).toHaveAttribute("title", address);
    expect(screen.getByTestId("stake")).toHaveAttribute(
      "aria-label",
      "Wallet stake1u9abcde",
    );
    expect(screen.getByTestId("stake")).toHaveClass("font-mono", "text-muted");
  });
});

describe("ProTag", () => {
  it("is a 10px uppercase mark", () => {
    render(<ProTag />);
    expect(screen.getByTestId("pro-tag")).toHaveClass("pro-tag");
    expect(screen.getByTestId("pro-tag")).toHaveAttribute("data-tone", "accent");
  });
});
