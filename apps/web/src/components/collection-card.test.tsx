import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { CollectionCard } from "./collection-card";
import type { CollectionRecord } from "@aggro/types";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function collection(overrides: Partial<CollectionRecord> = {}): CollectionRecord {
  return {
    policyId: "a".repeat(56),
    chain: "cardano",
    title: "Aggro Heroes",
    description: "",
    logo: "",
    banner: "",
    socials: {},
    ownerAddress: "addr",
    royaltyBps: 500,
    assetCount: 42,
    nftCount: 42,
    floorLovelace: "42000000",
    volumeLovelace: "880000000",
    ...overrides,
  };
}

describe("CollectionCard", () => {
  it("is a glass 16:10 tile that truncates the title", () => {
    render(<CollectionCard collection={collection()} />);
    const link = screen.getByRole("link");
    expect(link).toHaveAttribute("href", `/collections/cardano/${"a".repeat(56)}`);
    expect(link).toHaveClass("glass", "overflow-hidden", "rounded-2xl", "card-hover");
    expect(link.querySelector('[class*="aspect-[16/10]"]')).toBeTruthy();
    expect(screen.getByRole("heading", { level: 2 })).toHaveClass("truncate");
    expect(screen.getByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.getByTestId("chain-badge").querySelector("img")).toHaveAttribute(
      "src",
      "/brands/chains/cardano.svg",
    );
    const quotes = screen.getByTestId("collection-quotes");
    expect(quotes.querySelector("[data-quote=assets]")).toHaveTextContent("42");
    expect(quotes.querySelector("[data-quote=royalty]")).toBeNull();
  });

  it("can omit the chain badge", () => {
    render(<CollectionCard collection={collection()} showChain={false} />);
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Aggro Heroes" })).toBeInTheDocument();
  });

  it("uses the locked Aggro stock art when the owner has no media", () => {
    render(<CollectionCard collection={collection()} />);
    const srcs = [...document.querySelectorAll("img")].map((img) => img.getAttribute("src"));
    expect(srcs).toContain("/api/art/aggro-chain?kind=banner");
    expect(srcs).toContain("/api/art/aggro-chain?kind=logo");
  });

  it("uses a stored last-mint image and does not fetch assets", () => {
    const image = "https://cdn.example/latest.png";
    render(<CollectionCard collection={collection({ logo: image, banner: image })} />);
    const srcs = [...document.querySelectorAll("img")].map((img) => img.getAttribute("src"));
    expect(srcs).toContain(image);
    expect(srcs).not.toContain("/api/art/aggro-chain?kind=banner");
  });

  it("loads a mint thumbnail once the card is in view", async () => {
    const observers: IntersectionObserverCallback[] = [];
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        constructor(cb: IntersectionObserverCallback) {
          observers.push(cb);
        }
        observe() {}
        disconnect() {}
        unobserve() {}
      },
    );
    vi.stubGlobal(
      "fetch",
      vi.fn().mockResolvedValue({
        ok: true,
        json: async () => ({ image: "ipfs://mint" }),
      }),
    );
    render(<CollectionCard collection={collection()} />);
    expect(vi.mocked(fetch)).not.toHaveBeenCalled();
    observers[0]?.(
      [{ isIntersecting: true } as IntersectionObserverEntry],
      {} as IntersectionObserver,
    );
    await waitFor(() => {
      const srcs = [...document.querySelectorAll("img")].map((img) => img.getAttribute("src"));
      expect(srcs).toContain("https://gateway.pinata.cloud/ipfs/mint");
    });
  });

  it("keeps a CJK or empty title from stretching the card", () => {
    const { rerender } = render(
      <CollectionCard collection={collection({ title: "龍".repeat(80) })} />,
    );
    expect(screen.getByRole("heading", { level: 2 })).toHaveClass("min-w-0", "truncate");
    rerender(<CollectionCard collection={collection({ title: "" })} />);
    expect(screen.getByRole("link")).toHaveClass("overflow-hidden");
  });
});
