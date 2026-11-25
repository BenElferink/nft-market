import { useSyncExternalStore } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { CollectionDiscovery } from "./collection-discovery";
import { CartProvider } from "@/lib/cart";
import { ToastProvider } from "./toast";
import { mockBaseLoyalty } from "@/test/loyalty-fixtures";
import type { CollectionRecord, Listing } from "@aggro/types";

const routerTiming = vi.hoisted<{ heldSearch: string | null }>(() => ({ heldSearch: null }));

vi.mock("next/navigation", () => ({
  useRouter: () => ({ refresh: vi.fn() }),
  useSearchParams: function useSearchParams() {
    const search = useSyncExternalStore((notify) => {
      window.addEventListener("popstate", notify);
      return () => window.removeEventListener("popstate", notify);
    }, () => routerTiming.heldSearch ?? window.location.search, () => "");
    return new URLSearchParams(search);
  },
}));

const policy = "a".repeat(56);
const path = `/collections/cardano/${policy}`;
const collection: CollectionRecord = { policyId: policy, chain: "cardano", title: "Heroes", description: "", logo: "", banner: "", socials: {}, ownerAddress: "", nftCount: 2 };
const listings: Listing[] = ["Alpha", "Bravo"].map((name, index) => ({
  id: name, name, venue: "aggro", collectionPolicyId: policy, seller: "addr_seller", image: "", priceLovelace: String((index + 1) * 1000000),
  utxo: { txHash: "aa", index }, asset: { policyId: policy, unit: policy + "01", assetName: "01", quantity: "1" },
  traits: [{ trait: "Class", value: index ? "Captain" : "Scout" }],
}));
function desk(rows = listings) {
  return render(<ToastProvider><CartProvider><CollectionDiscovery collection={collection} listings={rows} offers={[]} events={[]} /></CartProvider></ToastProvider>);
}
beforeEach(() => {
  routerTiming.heldSearch = null;
  mockBaseLoyalty();
  window.history.replaceState(null, "", path);
  const replace = window.history.replaceState.bind(window.history);
  // Next's documented native-history integration updates useSearchParams.
  vi.spyOn(window.history, "replaceState").mockImplementation((...args) => {
    replace(...args);
    if (routerTiming.heldSearch === null) window.dispatchEvent(new PopStateEvent("popstate"));
  });
});
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); });

describe("collection discovery controls", () => {
  it("keeps successive keystrokes and filter edits while router search params lag", async () => {
    routerTiming.heldSearch = "";
    desk();
    const input = screen.getByRole("searchbox", { name: "Search assets", exact: true });
    window.history.replaceState(null, "", `${path}?other=keep#assets`);
    const entries = window.history.length;
    fireEvent.change(input, { target: { value: "A" } });
    expect(input).toHaveValue("A");
    fireEvent.change(input, { target: { value: "Al" } });
    expect(input).toHaveValue("Al");
    fireEvent.click(screen.getByTestId("asset-filters-open"));
    fireEvent.click(await screen.findByTestId("asset-sort"));
    fireEvent.click(screen.getByRole("option", { name: "Name", exact: true }));
    expect(input).toHaveValue("Al");
    expect(new URLSearchParams(window.location.search).get("q")).toBe("Al");
    expect(new URLSearchParams(window.location.search).get("sort")).toBe("name");
    expect(window.history.length).toBe(entries);
    expect(new URLSearchParams(window.location.search).get("other")).toBe("keep");
    expect(window.location.hash).toBe("#assets");
    // A delayed intermediate router observation must not overwrite the URL.
    act(() => {
      routerTiming.heldSearch = "?q=A";
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    expect(input).toHaveValue("Al");
    act(() => {
      routerTiming.heldSearch = null;
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    expect(input).toHaveValue("Al");
    act(() => {
      window.history.replaceState(null, "", `${path}?q=Bravo&other=keep#assets`);
      window.dispatchEvent(new PopStateEvent("popstate"));
    });
    expect(input).toHaveValue("Bravo");
  });

  it("restores URL filters on a fresh mount and clears all of them together", async () => {
    const params = new URLSearchParams({ q: "Bravo", sort: "name", dir: "desc", venue: "aggro", traits: JSON.stringify([{ trait: "Class", value: "Captain" }]) });
    window.history.replaceState(null, "", `${path}?${params}&other=keep#assets`);
    desk();
    expect(screen.getByPlaceholderText("Search assets")).toHaveValue("Bravo");
    await waitFor(() => expect(screen.getAllByTestId("listing-card")).toHaveLength(1));
    fireEvent.click(screen.getByTestId("asset-filters-open"));
    expect(await screen.findByTestId("asset-sort")).toHaveAttribute("data-value", "name");
    expect(screen.getByTestId("asset-sort-dir")).toHaveAttribute("data-dir", "desc");
    expect(screen.getByTestId("venue-filter")).toHaveAttribute("data-value", "aggro");
    expect(screen.getByTestId("asset-trait-Class")).toHaveAttribute("data-value", "Captain");
    fireEvent.click(screen.getByRole("button", { name: "Clear", exact: true }));
    await waitFor(() => expect(screen.getByPlaceholderText("Search assets")).toHaveValue(""));
    expect(window.location.search).toBe("?other=keep");
    expect(window.location.hash).toBe("#assets");
    expect(screen.getByTestId("asset-sort")).toHaveAttribute("data-value", "price");
    expect(screen.getByTestId("venue-filter")).toHaveAttribute("data-value", "all");
  });

  it("replaces the current entry, restores on remount and retains state across tabs", async () => {
    const view = desk();
    const entries = window.history.length;
    fireEvent.change(screen.getByPlaceholderText("Search assets"), { target: { value: "Bravo" } });
    await waitFor(() => expect(new URLSearchParams(window.location.search).get("q")).toBe("Bravo"));
    expect(window.history.length).toBe(entries);
    fireEvent.click(screen.getByRole("tab", { name: "Offers", exact: true }));
    fireEvent.click(screen.getByRole("tab", { name: "Assets", exact: true }));
    expect(screen.getByPlaceholderText("Search assets")).toHaveValue("Bravo");
    view.unmount();
    desk();
    expect(screen.getByPlaceholderText("Search assets")).toHaveValue("Bravo");
  });

  it("reports unavailable restored traits without silently dropping their filter", () => {
    window.history.replaceState(null, "", `${path}?traits=${encodeURIComponent('[{"trait":"Removed","value":"Old"}]')}`);
    desk();
    expect(screen.getByText(/Some restored attributes are unavailable/)).toBeInTheDocument();
    expect(screen.queryAllByTestId("listing-card")).toHaveLength(0);
    expect(new URLSearchParams(window.location.search).get("traits")).toContain("Removed");
  });

  it.each([
    { count: 20, value: "ok", message: /at most 20/ },
    { count: 10, value: "x".repeat(500), message: /too long to save/ },
  ])("keeps prior selections when another attribute exceeds a bound ($count existing)", async ({ count, value, message }) => {
    const traits = Array.from({ length: count }, (_, i) => ({ trait: `Trait ${i}`, value }));
    window.history.replaceState(null, "", `${path}?traits=${encodeURIComponent(JSON.stringify(traits))}`);
    desk([{ ...listings[0], traits: [...traits, { trait: "Extra", value }] }]);
    fireEvent.click(screen.getByTestId("asset-filters-open"));
    fireEvent.click(await screen.findByTestId("asset-trait-Extra"));
    fireEvent.click(screen.getByRole("option", { name: value, exact: true }));
    expect(screen.getByText(message)).toBeInTheDocument();
    expect(JSON.parse(new URLSearchParams(window.location.search).get("traits")!)).toEqual(traits);
    expect(screen.getAllByTestId("listing-card")).toHaveLength(1);
    expect(screen.getByTestId("asset-trait-Extra")).toHaveAttribute("data-value", "");
  });

  it("allows removing one attribute from a restored selection above the new-save URL budget", async () => {
    const traits = Array.from({ length: 20 }, (_, i) => ({ trait: `Trait ${i}`, value: "x".repeat(500) }));
    window.history.replaceState(null, "", `${path}?traits=${encodeURIComponent(JSON.stringify(traits))}`);
    desk([{ ...listings[0], traits }]);
    fireEvent.click(screen.getByTestId("asset-filters-open"));
    fireEvent.click(await screen.findByTestId("asset-trait-Trait 0"));
    fireEvent.click(screen.getByRole("option", { name: "All", exact: true }));
    expect(JSON.parse(new URLSearchParams(window.location.search).get("traits")!)).toEqual(traits.slice(1));
    expect(screen.queryByText(/too long to save/)).not.toBeInTheDocument();
  });
});
