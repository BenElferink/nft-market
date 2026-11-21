import { describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({ head: vi.fn() }));
vi.mock("next/navigation", () => ({ notFound: () => { throw new Error("NEXT_NOT_FOUND"); } }));
vi.mock("@/lib/collection-desk-loader", () => ({
  loadCollectionHead: mocks.head, loadCollectionDeskPart: vi.fn(), loadCollectionActivityPart: vi.fn(),
}));
vi.mock("@/components/collection-market", () => ({ CollectionMarket: () => null }));
vi.mock("@/lib/site", () => ({ pageMetadata: (value: unknown) => value }));
import CollectionPage, { generateMetadata } from "./page";

const params = Promise.resolve({ chain: "cardano", policy: "a".repeat(56) });

describe("collection page", () => {
  it("404s an unknown or empty collection", async () => {
    mocks.head.mockResolvedValue(undefined);
    await expect(CollectionPage({ params })).rejects.toThrow("NEXT_NOT_FOUND");
    mocks.head.mockResolvedValue({ policyId: "a".repeat(56), nftCount: 0 });
    await expect(CollectionPage({ params })).rejects.toThrow("NEXT_NOT_FOUND");
  });
  it("renders and builds metadata from the collection doc alone", async () => {
    mocks.head.mockResolvedValue({ policyId: "a".repeat(56), title: "Heroes", description: "d", nftCount: 5, chain: "cardano", logo: "", banner: "", socials: {} });
    expect(await CollectionPage({ params })).toBeTruthy();
    expect(await generateMetadata({ params })).toMatchObject({ title: "Heroes" });
  });
});
