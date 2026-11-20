import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import type { ContractRelease } from "@aggro/api";
import { VENUE_CAPABILITIES } from "@aggro/types";
import { ProtocolDesk, explorerScriptUrl } from "./protocol-desk";
import type { ProtocolChain, ProtocolOverview, ProtocolTip, ProtocolVenue } from "@/lib/protocol";

afterEach(cleanup);

const NOW = Date.parse("2026-11-20T12:00:30Z");
const zero = { count: 0, volumeLovelace: "0" };
const liquidity = (listingCount: number, d30: string, count30 = 1) => ({
  listingCount,
  sales: { "1d": zero, "7d": zero, "30d": { count: count30, volumeLovelace: d30 } },
});
const venue = (id: ProtocolVenue["venue"], extra: Partial<ProtocolVenue> = {}): ProtocolVenue => ({
  venue: id,
  status: "pending",
  actions: [],
  profiles: [],
  liquidity: liquidity(0, "0", 0),
  ...extra,
});
const okTip: ProtocolTip = {
  status: "ok",
  observedSlot: "123456789012345678",
  observedAt: "2026-11-20T12:00:18Z",
  stableTargetSlot: "123456789012343518",
  coveredSlot: "123456789012000000",
  distanceSlots: "343518",
  stabilitySlots: 2160,
};
function overview(tip: ProtocolTip = okTip, venues: ProtocolVenue[] = [venue("aggro")]): ProtocolOverview {
  const chain: ProtocolChain = { chain: "cardano", network: "mainnet", tip, venues };
  return { generatedAt: "2026-11-20T12:00:30Z", chains: [chain] };
}
const release: ContractRelease = {
  id: "release-1",
  network: "mainnet",
  seed: "seed",
  blueprintSha256: "b".repeat(64),
  serviceAddress: "addr1",
  scripts: {
    ask: { cbor: "", hash: "a".repeat(56), address: "addr1ask", language: "PlutusV3" },
    bid: { cbor: "", hash: "c".repeat(56), address: "addr1bid", language: "PlutusV3" },
    registry: { cbor: "", hash: "d".repeat(56), address: "addr1reg", language: "PlutusV3" },
  },
};
const view = (data = overview(), rel: ContractRelease | null = release) => render(<ProtocolDesk overview={data} release={rel} now={NOW} />);
const stat = (id: string) => screen.getByTestId(id);

describe("chain tip", () => {
  it("shows a synced tip with exactly grouped big slots and the observed age", () => {
    view();
    expect(screen.getByRole("heading", { level: 1, name: "Protocol" })).toBeInTheDocument();
    expect(screen.getByTestId("tip-status")).toHaveTextContent("Synced");
    expect(within(stat("tip-covered")).getByText("Covered through")).toBeInTheDocument();
    expect(stat("tip-covered")).toHaveTextContent("123,456,789,012,000,000");
    expect(stat("tip-target")).toHaveTextContent("Stable target");
    expect(stat("tip-observed")).toHaveTextContent("Observed live slot");
    expect(stat("tip-observed")).toHaveTextContent("123,456,789,012,345,678");
    expect(stat("tip-distance")).toHaveTextContent("343,518 slots");
    expect(screen.getByTestId("tip-age")).toHaveTextContent("Observed 12 s ago");
    expect(screen.getByText(/node head minus 2,160 slots/)).toBeInTheDocument();
  });
  it("labels a stale tip and keeps withheld values unknown rather than zero", () => {
    view(overview({ ...okTip, status: "stale", stableTargetSlot: null, distanceSlots: null }));
    expect(screen.getByTestId("tip-status")).toHaveTextContent("Stale");
    expect(stat("tip-observed")).toHaveTextContent("Last observed slot");
    expect(stat("tip-target").querySelector("dd")).toHaveTextContent(/^—$/);
    expect(stat("tip-distance").querySelector("dd")).toHaveTextContent(/^—$/);
  });
  it("labels an unavailable tip with every unknown value as a dash", () => {
    view(overview({ status: "unavailable", observedSlot: null, observedAt: null, stableTargetSlot: null, coveredSlot: null, distanceSlots: null, stabilitySlots: 2160 }));
    expect(screen.getByTestId("tip-status")).toHaveTextContent("Unavailable");
    for (const id of ["tip-covered", "tip-target", "tip-observed", "tip-distance"]) expect(stat(id).querySelector("dd")).toHaveTextContent(/^—$/);
    expect(screen.queryByTestId("tip-age")).not.toBeInTheDocument();
  });
  it("keeps a zero distance as zero when the target is known", () => {
    view(overview({ ...okTip, distanceSlots: "0" }));
    expect(stat("tip-distance")).toHaveTextContent("0 slots");
  });
});

describe("venues", () => {
  const venues = [
    venue("aggro", { liquidity: liquidity(4, "5000000", 2) }),
    venue("jpg-v2", { status: "pending", actions: ["buy"], profiles: [{ id: "jpg-v2-ask", role: "ask", paymentHash: "e".repeat(56), actions: ["buy"] }], liquidity: liquidity(10, "9007199254740993000000", 3) }),
    venue("jpg-v3", { status: "active", actions: ["buy", "unlist"], profiles: [{ id: "jpg-v3-ask", role: "ask", paymentHash: "f".repeat(56), actions: ["buy", "unlist"] }], liquidity: liquidity(5, "1000000", 2) }),
    venue("tokhun", { status: "disabled", profiles: [{ id: "tokhun-ask", role: "ask", paymentHash: "1".repeat(56), actions: [] }] }),
    venue("wayup", { actions: ["acceptOffer", "cancelOffer"], liquidity: liquidity(1, "250000", 1) }),
  ];
  it("merges JPG Store v2 and v3 once with exact BigInt sums and combined profiles", () => {
    view(overview(okTip, venues));
    const cards = screen.getAllByTestId("venue-card");
    const jpg = cards.filter(card => card.dataset.venue === "jpg");
    expect(jpg).toHaveLength(1);
    expect(screen.getAllByText("JPG Store")).toHaveLength(1);
    expect(within(jpg[0]).getByTestId("venue-listings")).toHaveTextContent("15");
    expect(within(jpg[0]).getByTestId("venue-sales-30d")).toHaveTextContent("5 sales");
    expect(within(jpg[0]).getByTestId("venue-sales-30d")).toHaveTextContent("₳9,007,199,254,740,994");
    expect(within(jpg[0]).getByTestId("venue-status")).toHaveTextContent("Active");
    expect(within(jpg[0]).getAllByTestId("venue-profile")).toHaveLength(2);
    expect(within(jpg[0]).getByTestId("venue-actions")).toHaveTextContent("Buy · Unlist");
  });
  it("uses readable status labels and sorts active/pending by 30d volume with disabled last", () => {
    view(overview(okTip, venues));
    const cards = screen.getAllByTestId("venue-card");
    expect(cards.map(card => card.dataset.venue)).toEqual(["jpg", "aggro", "wayup", "tokhun"]);
    const tokhun = cards.at(-1)!;
    expect(within(tokhun).getByTestId("venue-status")).toHaveTextContent("Disabled");
    expect(within(tokhun).getByTestId("venue-actions")).toHaveTextContent("None");
    expect(within(cards[1]).getByTestId("venue-status")).toHaveTextContent("Pending activation");
    expect(within(cards[2]).getByTestId("venue-actions")).toHaveTextContent("Accept offer · Cancel offer");
  });
  it("derives Aggro's actions from the shared capability matrix, not the empty API list", () => {
    view(overview(okTip, [venue("aggro")]));
    const text = screen.getByTestId("venue-actions").textContent!;
    expect(VENUE_CAPABILITIES.aggro.collectionOffer).toBe(true);
    expect(text).toContain("Buy");
    expect(text).toContain("List");
    expect(text).toContain("Collection offer");
    expect(text).toContain("Update price");
    expect(text).not.toContain("Migrate");
  });
  it("computes share of total 30d volume and leaves unknown liquidity as a dash", () => {
    view(overview(okTip, [venue("aggro", { liquidity: liquidity(1, "3000000") }), venue("wayup", { liquidity: liquidity(1, "1000000") })]));
    const [first, second] = screen.getAllByTestId("venue-card");
    expect(within(first).getByTestId("venue-share")).toHaveTextContent("75.0%");
    expect(within(second).getByTestId("venue-share")).toHaveTextContent("25.0%");
    cleanup();
    view(overview(okTip, [venue("aggro", { liquidity: null }), venue("wayup", { liquidity: null })]));
    for (const card of screen.getAllByTestId("venue-card")) {
      expect(within(card).getByTestId("venue-listings")).toHaveTextContent("—");
      expect(within(card).getByTestId("venue-share")).toHaveTextContent("—");
      expect(within(card).getByTestId("venue-sales-30d")).toHaveTextContent("—");
    }
  });
  it("shows no share when total volume is zero", () => {
    view(overview(okTip, [venue("aggro"), venue("wayup")]));
    for (const card of screen.getAllByTestId("venue-card")) expect(within(card).getByTestId("venue-share")).toHaveTextContent("—");
  });
  it("exposes copyable payment hashes in a labelled disclosure", () => {
    view(overview(okTip, venues));
    expect(screen.getAllByRole("button", { name: /^Copy payment hash of / }).length).toBeGreaterThan(0);
    expect(screen.getAllByText(/Registry profiles/).length).toBeGreaterThan(0);
  });
});

describe("fees and contracts", () => {
  it("renders the fee schedule from the shared constants and the Fee benefits link", () => {
    view();
    const fees = screen.getByTestId("fee-schedule");
    expect(fees).toHaveTextContent("₳5");
    expect(fees).toHaveTextContent("₳2");
    expect(fees).toHaveTextContent("₳25");
    expect(within(fees).getByRole("link", { name: "Fee benefits" })).toHaveAttribute("href", "/discounts");
  });
  it("lists the release with copyable hashes", () => {
    view();
    expect(screen.getByTestId("release-id")).toHaveTextContent("release-1");
    expect(screen.getByRole("button", { name: "Copy Ask script hash" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy Blueprint SHA-256" })).toBeInTheDocument();
    expect(screen.getByText("b".repeat(64))).toBeInTheDocument();
  });
  it("links script hashes to the explorer safely and leaves the blueprint hash unlinked", () => {
    view();
    const link = screen.getByRole("link", { name: "View Ask script hash on explorer" });
    expect(link).toHaveAttribute("href", `https://cexplorer.io/script/${"a".repeat(56)}`);
    expect(link).toHaveAttribute("rel", "noopener noreferrer");
    expect(screen.queryByRole("link", { name: /Blueprint/ })).not.toBeInTheDocument();
  });
  it("says so when no release is published", () => {
    view(overview(), null);
    expect(screen.getByTestId("release-missing")).toHaveTextContent("Contract release not yet published");
  });
  it("shows Midnight as coming soon without other chains", () => {
    view();
    const midnight = screen.getByTestId("midnight-soon");
    expect(midnight).toHaveTextContent("Midnight");
    expect(midnight).toHaveTextContent("Coming soon");
    expect(screen.queryByText(/Bitcoin|Dogecoin/)).not.toBeInTheDocument();
  });
});

describe("review fixes", () => {
  it("builds the explorer host from the network and only for 56-hex hashes", () => {
    view(overview(okTip, [venue("wayup", { profiles: [{ id: "wayup-ask", role: "ask", paymentHash: "c".repeat(56), actions: [] }, { id: "bad", role: "ask", paymentHash: "xyz", actions: [] }] })]), { ...release, network: "preprod" });
    expect(screen.getByRole("link", { name: "View Ask script hash on explorer" })).toHaveAttribute("href", `https://preprod.cexplorer.io/script/${"a".repeat(56)}`);
    expect(explorerScriptUrl("preview", "a".repeat(56))).toBe(`https://preview.cexplorer.io/script/${"a".repeat(56)}`);
    expect(explorerScriptUrl("mainnet", "A".repeat(56))).toBeNull();
    // The mainnet chain's profile uses cexplorer.io; the malformed hash has a copy button and no link.
    expect(screen.getByRole("link", { name: "View script wayup-ask on explorer" })).toHaveAttribute("href", `https://cexplorer.io/script/${"c".repeat(56)}`);
    expect(screen.queryByRole("link", { name: "View script bad on explorer" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Copy payment hash of bad" })).toBeInTheDocument();
  });
  it("renders a venue with a malformed volume as unknown instead of throwing", () => {
    view(overview(okTip, [venue("wayup", { liquidity: liquidity(3, "12x") })]));
    const card = screen.getAllByTestId("venue-card").find(c => c.getAttribute("data-venue") === "wayup")!;
    expect(within(card).getByTestId("venue-listings")).toHaveTextContent("—");
    expect(within(card).getByTestId("venue-sales-30d")).toHaveTextContent("—");
  });
  it("pluralises sales and shows <0.1% for a tiny non-zero share", () => {
    view(overview(okTip, [
      venue("wayup", { liquidity: { listingCount: 1, sales: { "1d": { count: 1, volumeLovelace: "1000000" }, "7d": zero, "30d": { count: 2, volumeLovelace: "1000000" } } } }),
      venue("flipr", { liquidity: liquidity(1, "9999000000", 3) }),
    ]));
    const card = screen.getAllByTestId("venue-card").find(c => c.getAttribute("data-venue") === "wayup")!;
    expect(within(card).getByTestId("venue-sales-1d")).toHaveTextContent("1 sale");
    expect(within(card).getByTestId("venue-sales-1d")).not.toHaveTextContent("1 sales");
    expect(within(card).getByTestId("venue-sales-7d")).toHaveTextContent("0 sales");
    expect(within(card).getByTestId("venue-sales-30d")).toHaveTextContent("2 sales");
    expect(within(card).getByTestId("venue-share")).toHaveTextContent("<0.1%");
  });
  it("labels the action list on every card", () => {
    view();
    expect(screen.getAllByText("Supported actions").length).toBe(screen.getAllByTestId("venue-card").length);
  });
});
