import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import { CollectionQuotes } from "./collection-quotes";
import { AdaUsdProvider } from "./ada-usd";
import type { CollectionRecord } from "@aggro/types";
import { MockWalletSession } from "./wallet-session";

vi.mock("next/navigation", () => ({
  useRouter: () => ({ refresh: vi.fn() }),
}));

afterEach(cleanup);

function collection(
  overrides: Partial<CollectionRecord> = {},
): CollectionRecord {
  return {
    policyId: "aa",
    chain: "cardano",
    title: "Heroes",
    description: "",
    logo: "",
    banner: "",
    socials: {},
    ownerAddress: "addr",
    royaltyBps: 500,
    floorLovelace: "42000000",
    bestBidLovelace: "35000000",
    assetCount: 5,
    nftCount: 5,
    volumeLovelace: "880000000",
    ...overrides,
  };
}

describe("CollectionQuotes", () => {
  it("shows floor, volume, and royalty as titled boxes", () => {
    render(<CollectionQuotes collection={collection()} />);
    const quotes = screen.getByTestId("collection-quotes");
    const floor = quotes.querySelector("[data-quote=floor]");
    const volume = quotes.querySelector("[data-quote=volume]");
    const royalty = quotes.querySelector("[data-quote=royalty]");
    expect(floor).toHaveTextContent("Floor");
    expect(floor).toHaveTextContent("₳42");
    expect(within(floor as HTMLElement).getByText("₳42")).not.toHaveClass(
      "text-accent",
    );
    expect(volume).toHaveTextContent("Volume");
    expect(volume).toHaveTextContent("₳880");
    expect(within(volume as HTMLElement).getByText("₳880")).not.toHaveClass(
      "text-up",
    );
    expect(within(volume as HTMLElement).getByText("₳880")).not.toHaveClass(
      "text-down",
    );
    expect(royalty).toHaveTextContent("Royalty");
    expect(royalty).toHaveTextContent("5%");
    expect(quotes.querySelector(".chip")).toBeNull();
    expect(quotes.querySelector("[data-quote=assets]")).toBeNull();
    expect(screen.queryByText(/bid/i)).not.toBeInTheDocument();
  });

  it("uses the collection chain currency symbol", () => {
    const { rerender } = render(
      <CollectionQuotes collection={collection({ chain: "midnight" })} />,
    );
    const quotes = screen.getByTestId("collection-quotes");
    expect(quotes.querySelector("[data-quote=floor]")).toHaveTextContent("◆42");
    expect(quotes.querySelector("[data-quote=volume]")).toHaveTextContent(
      "◆880",
    );
    expect(quotes).not.toHaveTextContent("₳42");
    rerender(
      <CollectionQuotes collection={collection({ chain: "midnight" })} />,
    );
    expect(
      screen
        .getByTestId("collection-quotes")
        .querySelector("[data-quote=floor]"),
    ).toHaveTextContent("◆42");
  });

  it("adds CIP-68 assets and policy on the collection header without mint dates", () => {
    render(
      <CollectionQuotes
        size="header"
        collection={collection({
          nftCount: 3,
          onChainAssetCount: 6,
          metadataStandard: "cip-68",
          firstMintAt: "2025-08-01T12:00:00.000Z",
          lastMintAt: "2026-09-20T08:15:00.000Z",
          policyLocked: false,
        })}
      />,
    );
    const quotes = screen.getByTestId("collection-quotes");
    expect(quotes).toHaveClass("grid", "grid-cols-2");
    const assets = quotes.querySelector("[data-quote=assets]") as HTMLElement;
    expect(assets.querySelectorAll("p")).toHaveLength(2);
    expect(assets).toHaveTextContent("3");
    expect(within(assets).getByText("CIP-68 • 6 on-chain")).toHaveClass(
      "truncate",
    );
    expect(assets.querySelector("p:last-child")).toHaveAttribute(
      "title",
      "3 • CIP-68 • 6 on-chain",
    );
    expect(quotes.querySelector("[data-quote=first-mint]")).toBeNull();
    expect(quotes.querySelector("[data-quote=last-mint]")).toBeNull();
    expect(quotes.querySelector("[data-quote=policy]")).toHaveTextContent(
      "Open",
    );
    expect(screen.getByTestId("policy-lock")).toHaveAttribute(
      "data-locked",
      "false",
    );
    expect(screen.getByTestId("policy-lock")).toHaveClass("text-down");
    expect(screen.getByTestId("policy-lock").querySelector("svg")).toBeTruthy();
    // The indexer's sync marker is an owner tool: a guest sees neither the cell nor its re-sync button.
    expect(quotes.querySelector("[data-quote=sync]")).toBeNull();
    expect(screen.queryByTestId("collection-sync")).toBeNull();
    expect(screen.queryByTestId("collection-resync")).toBeNull();
  });

  it("shows the sync cell, in a calm tone, only to the collection owner", () => {
    const record = collection({ assetsComplete: false });
    const { rerender } = render(
      <MockWalletSession address="addr_other" chain="cardano"><CollectionQuotes size="header" collection={record} /></MockWalletSession>,
    );
    expect(screen.queryByTestId("collection-sync")).toBeNull();
    rerender(
      <MockWalletSession address="addr" chain="cardano"><CollectionQuotes size="header" collection={record} /></MockWalletSession>,
    );
    const quotes = screen.getByTestId("collection-quotes");
    expect(quotes.querySelector("[data-quote=sync]")).toBeTruthy();
    expect(screen.getByTestId("collection-sync")).toHaveAttribute("data-complete", "false");
    expect(screen.getByTestId("collection-sync")).toHaveTextContent("Indexing");
    expect(screen.getByTestId("collection-sync").querySelector(".text-down")).toBeNull();
    expect(screen.getByTestId("collection-resync")).toBeDisabled();
  });

  it("colors a locked policy positive with a closed lock", () => {
    render(
      <CollectionQuotes
        size="header"
        collection={collection({ policyLocked: true })}
      />,
    );
    const status = screen.getByTestId("policy-lock");
    expect(status).toHaveTextContent("Locked");
    expect(status).toHaveAttribute("data-locked", "true");
    expect(status).toHaveClass("text-up");
    expect(status.querySelector("svg")).toBeTruthy();
  });

  it("shows a scheduled lock date and exact UTC time without hover", () => {
    render(
      <CollectionQuotes
        size="header"
        collection={collection({
          policyLocked: false,
          policyExpiresAt: "2099-07-18T14:23:45.000Z",
        })}
      />,
    );
    const status = screen.getByTestId("policy-lock");
    expect(status).toHaveTextContent("Locks");
    expect(status).toHaveTextContent("2099-07-18");
    expect(status).toHaveTextContent("14:23:45 UTC");
    expect(status).toHaveClass("text-down");
    expect(status).toHaveAttribute("data-locked", "false");
    expect(status.querySelector("time")).toHaveAttribute(
      "datetime",
      "2099-07-18T14:23:45.000Z",
    );
    expect(screen.getByLabelText("2099-07-18T14:23:45.000Z")).toBeVisible();
    expect(status).toHaveTextContent("signing keys may no longer be available");
  });

  it("uses the API's expired result for a policy with an expiry", () => {
    render(
      <CollectionQuotes
        size="header"
        collection={collection({
          policyLocked: true,
          policyExpiresAt: "2020-07-18T14:23:45Z",
        })}
      />,
    );
    expect(screen.getByTestId("policy-lock")).toHaveTextContent("Locked");
    expect(screen.queryByText("Locks")).not.toBeInTheDocument();
  });

  it.each(["not-a-date", "2099-02-30T12:00:00Z", "2099-07-18", ""])(
    "shows Unknown for malformed policy expiry %s",
    (policyExpiresAt) => {
      render(
        <CollectionQuotes
          size="header"
          collection={collection({ policyLocked: false, policyExpiresAt })}
        />,
      );
      expect(screen.getByText("Unknown")).toBeVisible();
      expect(screen.queryByTestId("policy-lock")).not.toBeInTheDocument();
    },
  );

  it("does not infer closure from an expiry without policy evidence", () => {
    render(
      <CollectionQuotes
        size="header"
        collection={collection({ policyExpiresAt: "2020-07-18T14:23:45Z" })}
      />,
    );
    expect(screen.getByText("Unknown")).toBeVisible();
  });

  it("shows USD next to floor and volume on the collection header", () => {
    render(
      <AdaUsdProvider initialUsdPerAda={0.5}>
        <CollectionQuotes
          size="header"
          collection={collection({ volumeLovelace: "880000000" })}
        />
      </AdaUsdProvider>,
    );
    const quotes = screen.getByTestId("collection-quotes");
    const floor = quotes.querySelector("[data-quote=floor]") as HTMLElement;
    const volume = quotes.querySelector("[data-quote=volume]") as HTMLElement;
    expect(within(floor).getByTestId("usd-hint")).toHaveTextContent("($21.00)");
    expect(within(volume).getByTestId("usd-hint")).toHaveTextContent(
      "($440.00)",
    );
    expect(
      quotes
        .querySelector("[data-quote=royalty]")
        ?.querySelector("[data-testid=usd-hint]"),
    ).toBeNull();
  });

  it("does not show USD on compact collection cards", () => {
    render(
      <AdaUsdProvider initialUsdPerAda={0.5}>
        <CollectionQuotes collection={collection()} />
      </AdaUsdProvider>,
    );
    expect(screen.queryByTestId("usd-hint")).not.toBeInTheDocument();
  });

  it("shows empty volume without a color class", () => {
    render(
      <CollectionQuotes
        collection={collection({
          volumeLovelace: undefined,
          assetCount: 0,
          royaltyBps: 0,
        })}
      />,
    );
    const volume = screen
      .getByTestId("collection-quotes")
      .querySelector("[data-quote=volume]");
    expect(within(volume as HTMLElement).getByText("₳0")).not.toHaveClass(
      "text-down",
    );
    expect(
      screen
        .getByTestId("collection-quotes")
        .querySelector("[data-quote=royalty]"),
    ).toHaveTextContent("0%");
  });

  it("can hide royalty and override volume", () => {
    render(
      <CollectionQuotes
        collection={collection()}
        volumeLovelace="210000000"
        showRoyalty={false}
      />,
    );
    const quotes = screen.getByTestId("collection-quotes");
    expect(quotes.querySelector("[data-quote=volume]")).toHaveTextContent(
      "₳210",
    );
    expect(quotes.querySelector("[data-quote=royalty]")).toBeNull();
    expect(quotes).toHaveClass("grid-cols-2");
  });

  it("shows catalog NFT count, not total indexed assets when a policy has tokens", () => {
    render(
      <CollectionQuotes
        size="header"
        collection={collection({ assetCount: 2, nftCount: 1 })}
        showAssets
      />,
    );
    expect(
      screen
        .getByTestId("collection-quotes")
        .querySelector("[data-quote=assets]"),
    ).toHaveTextContent("1");
  });

  it("shows assets before floor and volume on collection cards", () => {
    render(
      <CollectionQuotes
        collection={collection({ nftCount: 1234 })}
        showAssets
        showRoyalty={false}
      />,
    );
    const quotes = screen.getByTestId("collection-quotes");
    const order = [...quotes.children].map((node) =>
      node.getAttribute("data-quote"),
    );
    expect(order).toEqual(["assets", "floor", "volume"]);
    expect(quotes.querySelector("[data-quote=assets]")).toHaveTextContent(
      "1.23k",
    );
    expect(quotes.querySelector("[data-quote=royalty]")).toBeNull();
    expect(quotes).toHaveClass("grid-cols-3");
  });

  it("shows an unknown policy explicitly while leaving an empty floor as a dash", () => {
    render(
      <CollectionQuotes
        size="header"
        collection={collection({
          floorLovelace: "0",
          policyLocked: undefined,
          volumeLovelace: "0",
        })}
      />,
    );
    const quotes = screen.getByTestId("collection-quotes");
    expect(quotes.querySelector("[data-quote=floor]")).toHaveTextContent("-");
    expect(quotes.querySelector("[data-quote=policy]")).toHaveTextContent("Unknown");
    expect(quotes.querySelector("[data-quote=volume]")).toHaveTextContent("₳0");
    expect(screen.queryByTestId("policy-lock")).not.toBeInTheDocument();
  });

  it("formats a 100% royalty without wrapping the label", () => {
    render(<CollectionQuotes collection={collection({ royaltyBps: 10000 })} />);
    const royalty = screen
      .getByTestId("collection-quotes")
      .querySelector("[data-quote=royalty]");
    expect(royalty).toHaveTextContent("100%");
    expect(royalty?.querySelector("p:last-child")).toHaveClass(
      "whitespace-nowrap",
    );
  });

  it("does not let a huge floor blow the header row", () => {
    render(
      <CollectionQuotes
        size="header"
        collection={collection({ floorLovelace: "999999999999000000" })}
      />,
    );
    const floor = screen
      .getByTestId("collection-quotes")
      .querySelector("[data-quote=floor]");
    expect(floor).toHaveClass("overflow-hidden");
    expect(floor?.querySelector("[title]")).toBeTruthy();
  });

  it("renders a 100% royalty without wrapping the card grid", () => {
    render(<CollectionQuotes collection={collection({ royaltyBps: 10000 })} />);
    const royalty = screen
      .getByTestId("collection-quotes")
      .querySelector("[data-quote=royalty]");
    expect(royalty).toHaveTextContent("100%");
    expect(royalty?.querySelector("p:last-child")).toHaveClass(
      "whitespace-nowrap",
      "overflow-hidden",
    );
  });
});
