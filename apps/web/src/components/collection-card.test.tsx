import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import { CollectionCard } from "./collection-card";
import type { CollectionRecord } from "@aggro/types";

const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
const unit = `${"a".repeat(56)}000de14001`;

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
    expect(screen.getByTestId("chain-badge").querySelector(".chain-currency-symbol")).toHaveAttribute(
      "data-chain",
      "cardano",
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
    expect(srcs).toContain("/art/banner.svg");
    expect(srcs).toContain("/art/logo.svg");
  });

  it("uses a stored last-mint image and does not fetch assets", () => {
    const image = "https://cdn.example/latest.png";
    render(<CollectionCard collection={collection({ logo: image, banner: image })} />);
    const srcs = [...document.querySelectorAll("img")].map((img) => img.getAttribute("src"));
    expect(srcs).toContain(image);
    expect(srcs).not.toContain("/art/banner.svg");
  });

  it("renders a known latest mint by unit without fetching or waiting for intersection", () => {
    const fetcher = vi.fn();
    const observer = vi.fn();
    vi.stubGlobal("fetch", fetcher);
    vi.stubGlobal("IntersectionObserver", observer);
    render(<CollectionCard collection={collection({ latestMintImage: `ipfs://${cid}/known.png` })} latestMintUnit={unit} />);
    const images = [...document.querySelectorAll("img")];
    expect(images).toHaveLength(2);
    for (const image of images) {
      expect(image.getAttribute("src")).toMatch(new RegExp(`/ipfs/asset/${unit}/(thumb512|still)$`));
      expect(image).toHaveAttribute("loading", "lazy");
    }
    expect(fetcher).not.toHaveBeenCalled();
    expect(observer).not.toHaveBeenCalled();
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
      vi.fn().mockImplementation(async () => new Response(`{"image":"ipfs://${cid}/mint.png","unit":"${unit}"}`, { headers: { "content-type": "application/json" } })),
    );
    render(<CollectionCard collection={collection()} />);
    expect(vi.mocked(fetch)).not.toHaveBeenCalled();
    observers[0]?.(
      [{ isIntersecting: true } as IntersectionObserverEntry],
      {} as IntersectionObserver,
    );
    await waitFor(() => {
      const srcs = [...document.querySelectorAll("img")].map((img) => img.getAttribute("src"));
      expect(srcs).toContain(`https://api.aggro.pro/ipfs/asset/${unit}/thumb512`);
      expect(srcs.some(src => src?.includes(`/ipfs/${cid}`))).toBe(false);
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

  it("ignores an old policy thumbnail that completes after the card switches policies", async () => {
    const observers: IntersectionObserverCallback[] = [];
    vi.stubGlobal("IntersectionObserver", class {
      constructor(callback: IntersectionObserverCallback) { observers.push(callback); }
      observe() {}
      disconnect() {}
      unobserve() {}
    });
    let finishOld!: (response: Response) => void;
    const fetcher = vi.fn()
      .mockImplementationOnce(() => new Promise<Response>(resolve => { finishOld = resolve; }))
      .mockImplementationOnce(async () => new Response('{"image":"https://images.example/current.png"}', { headers: { "content-type": "application/json" } }));
    vi.stubGlobal("fetch", fetcher);
    const { rerender } = render(<CollectionCard collection={collection()} />);
    observers[0]([{ isIntersecting: true } as IntersectionObserverEntry], {} as IntersectionObserver);
    rerender(<CollectionCard collection={collection({ policyId: "b".repeat(56), title: "Current policy" })} />);
    observers[1]([{ isIntersecting: true } as IntersectionObserverEntry], {} as IntersectionObserver);
    await waitFor(() => expect([...document.querySelectorAll("img")].map(img => img.src)).toContain("https://images.example/current.png"));
    finishOld(new Response('{"image":"https://images.example/old.png"}', { headers: { "content-type": "application/json" } }));
    await waitFor(() => expect(fetcher).toHaveBeenCalledTimes(2));
    await new Promise(resolve => setTimeout(resolve, 0));
    expect([...document.querySelectorAll("img")].map(img => img.src)).toContain("https://images.example/current.png");
    expect([...document.querySelectorAll("img")].map(img => img.src)).not.toContain("https://images.example/old.png");
  });
});
