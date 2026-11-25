import { describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({ head: vi.fn() }));
vi.mock("next/navigation", () => ({ notFound: () => { throw new Error("NEXT_NOT_FOUND"); } }));
vi.mock("@/lib/collection-desk-loader", () => ({
  loadCollectionHead: mocks.head, loadCollectionDeskPart: vi.fn(), loadCollectionActivityPart: vi.fn(),
}));
vi.mock("@/components/collection-market", () => ({ CollectionMarket: () => null }));
vi.mock("@/lib/site", () => ({ pageMetadata: (value: unknown) => value }));
import CollectionPage, { generateMetadata } from "./page";
import CollectionLayout from "./layout";

const params = Promise.resolve({ chain: "cardano", policy: "a".repeat(56) });

describe("collection page", () => {
  it("404s an unknown or empty collection", async () => {
    mocks.head.mockResolvedValue(undefined);
    await expect(CollectionPage({ params })).rejects.toThrow("NEXT_NOT_FOUND");
    mocks.head.mockResolvedValue({ policyId: "a".repeat(56), nftCount: 0 });
    await expect(CollectionPage({ params })).rejects.toThrow("NEXT_NOT_FOUND");
  });
  it("resolves the collection in the layout, above the loading boundary, so an unknown one is a real 404", async () => {
    mocks.head.mockResolvedValue(undefined);
    await expect(CollectionLayout({ children: "x", params })).rejects.toThrow("NEXT_NOT_FOUND");
    mocks.head.mockResolvedValue({ policyId: "a".repeat(56), nftCount: 0 });
    await expect(CollectionLayout({ children: "x", params })).rejects.toThrow("NEXT_NOT_FOUND");
    mocks.head.mockResolvedValue({ policyId: "a".repeat(56), nftCount: 3 });
    await expect(CollectionLayout({ children: "x", params })).resolves.toBe("x");
  });
  it("lets an outage reach the error boundary instead of a 404", async () => {
    mocks.head.mockRejectedValue(new Error("API down"));
    await expect(CollectionLayout({ children: "x", params })).rejects.toThrow("API down");
  });
  it("renders and builds metadata from the collection doc alone", async () => {
    mocks.head.mockResolvedValue({ policyId: "a".repeat(56), title: "Heroes", description: "d", nftCount: 5, chain: "cardano", logo: "", banner: "", socials: {} });
    expect(await CollectionPage({ params })).toBeTruthy();
    expect(await generateMetadata({ params })).toMatchObject({ title: "Heroes" });
  });
});
