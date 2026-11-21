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

describe("AssetMediaGallery files route", () => {
  const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
  const gateway = `https://gateway.pinata.cloud/ipfs/${cid}`;
  const files = (extra: object[]) => ({
    ...listing,
    image: `${gateway}/hero.png`,
    files: [{ src: `${gateway}/hero.png`, mime: "image/png" }, ...extra] as Listing["files"],
  });

  it("addresses a file by its position in the catalogue files list, not the display order", () => {
    // The catalogue lists the synthesized image first, so the audio is files[1].
    const { container } = render(<AssetMediaGallery listing={files([{ src: `${gateway}/a.mp3`, mime: "audio/mpeg" }])} />);
    fireEvent.click(screen.getAllByTestId("asset-media-thumb")[1]!);
    expect(container.querySelector('[data-testid="asset-media"] audio')).toHaveAttribute("src", `https://api.aggro.pro/ipfs/asset/${listing.asset.unit}/files/1`);
  });

  it("matches image and files across stored forms (old gateway URL against ipfs://)", () => {
    const mixed = { ...listing, image: `${gateway}/hero.png`, files: [{ src: `ipfs://${cid}/hero.png`, mime: "image/png" }, { src: `ipfs://${cid}/a.mp3`, mime: "audio/mpeg" }] as Listing["files"] };
    const { container } = render(<AssetMediaGallery listing={mixed} />);
    // The image still uses the asset route, and is not listed twice.
    expect(container.querySelector('[data-testid="asset-media"] img')?.getAttribute("src")).toMatch(new RegExp(`/ipfs/asset/${listing.asset.unit}/large$`));
    expect(screen.getAllByTestId("asset-media-thumb")).toHaveLength(2);
    fireEvent.click(screen.getAllByTestId("asset-media-thumb")[1]!);
    expect(container.querySelector('[data-testid="asset-media"] audio')).toHaveAttribute("src", `https://api.aggro.pro/ipfs/asset/${listing.asset.unit}/files/1`);
  });

  it("serves HTML by the files route directory form so relative assets resolve", () => {
    const { container } = render(<AssetMediaGallery listing={files([{ src: `${gateway}/index.html`, mime: "text/html" }])} />);
    fireEvent.click(screen.getAllByTestId("asset-media-thumb")[1]!);
    const frame = container.querySelector("iframe")!;
    expect(frame).toHaveAttribute("src", `https://api.aggro.pro/ipfs/asset/${listing.asset.unit}/files/1/`);
    expect(frame).toHaveAttribute("sandbox", "allow-scripts");
  });

  it("skips the files route when the media is the synthesized image field", () => {
    const video = `${gateway}/v.mp4`;
    const { container } = render(<AssetMediaGallery listing={{ ...listing, image: video, files: [{ src: video, mime: "video/mp4" }] }} />);
    expect(container.querySelector('[data-testid="asset-media"] video')?.getAttribute("src")).toContain(`/ipfs/${cid}/v.mp4`);
    expect(container.querySelector('[data-testid="asset-media"] video')?.getAttribute("src")).not.toContain("/files/");
  });

  it("serves audio and video by the bare file URL", () => {
    const { container } = render(<AssetMediaGallery listing={files([{ src: `${gateway}/a.mp3`, mime: "audio/mpeg" }, { src: `${gateway}/v.mp4`, mime: "video/mp4" }])} />);
    fireEvent.click(screen.getAllByTestId("asset-media-thumb")[1]!);
    expect(container.querySelector('[data-testid="asset-media"] audio')).toHaveAttribute("src", `https://api.aggro.pro/ipfs/asset/${listing.asset.unit}/files/1`);
    fireEvent.click(screen.getAllByTestId("asset-media-thumb")[2]!);
    expect(container.querySelector('[data-testid="asset-media"] video')).toHaveAttribute("src", `https://api.aggro.pro/ipfs/asset/${listing.asset.unit}/files/2`);
  });

  it("keeps the legacy path when the file is not in the catalogue files list", () => {
    const { container } = render(<AssetMediaGallery listing={{ ...listing, image: `${gateway}/index.html`, files: undefined }} />);
    expect(container.querySelector("iframe")).toHaveAttribute("src", expect.stringContaining(`/ipfs/${cid}/index.html`));
    expect(container.querySelector("iframe")?.getAttribute("src")).not.toContain("/files/");
  });
});
