import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { AssetMediaGallery } from "./asset-media-gallery";
import type { Listing } from "@aggro/types";

afterEach(cleanup);

const listing: Listing = {
  id: "t1",
  venue: "aggro",
  utxo: { txHash: "aa", index: 0 },
  asset: { quantity: "1",
    policyId: "a".repeat(56),
    assetName: "01",
    unit: `${"a".repeat(56)}01`,
  },
  name: "Alpha",
  image: "/hero.svg",
  priceLovelace: "1",
  seller: "addr",
  collectionPolicyId: "a".repeat(56),
};

describe("AssetMediaGallery", () => {
  it("hides thumbs for a single file and uses the shared media surface", () => {
    render(<AssetMediaGallery listing={listing} />);
    expect(screen.getByTestId("asset-media")).toHaveClass("surface-panel");
    expect(screen.queryByTestId("asset-media-thumbs")).not.toBeInTheDocument();
  });

  it("rings the selected extra file in accent", () => {
    render(
      <AssetMediaGallery
        listing={{
          ...listing,
          files: [
            { src: "/hero.svg", name: "Hero", mime: "image/svg+xml" },
            { src: "/demo/clip.webm", name: "Clip", mime: "video/webm" },
          ],
        }}
      />,
    );
    const thumbs = screen.getAllByTestId("asset-media-thumb");
    expect(thumbs).toHaveLength(2);
    expect(thumbs[0]).toHaveAttribute("aria-pressed", "true");
    expect(thumbs[0]).toHaveClass("ring-accent");
    fireEvent.click(thumbs[1]!);
    expect(thumbs[1]).toHaveAttribute("aria-pressed", "true");
    expect(thumbs[1]).toHaveClass("ring-accent");
    expect(thumbs[0]).toHaveClass("ring-border");
  });
});

describe("AssetMediaGallery asset route", () => {
  it("uses the large asset route for the catalogue image only", () => {
    const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
    const { container } = render(<AssetMediaGallery listing={{ ...listing, image: `ipfs://${cid}/one.png`, files: [{ src: `ipfs://${cid}/two.png`, mime: "image/png", name: "Alternate" }] }} />);
    const hero = () => container.querySelector('[data-testid="asset-media"] img')!;
    expect(hero().getAttribute("src")).toMatch(new RegExp(`/ipfs/asset/${listing.asset.unit}/large$`));
    fireEvent.click(screen.getAllByTestId("asset-media-thumb")[1]!);
    expect(hero().getAttribute("src")).toMatch(new RegExp(`/ipfs/${cid}/two.png$`));
  });
});
