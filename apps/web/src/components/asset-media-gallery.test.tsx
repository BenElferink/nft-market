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
    // The scrolling strip clips both axes, so it pads out room for the rings and focus outline.
    expect(screen.getByTestId("asset-media-thumbs")).toHaveClass("overflow-x-auto", "p-1.5", "-mx-1.5", "-mt-1.5");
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
    // An extra image file loads through the files route, by its catalogue index.
    expect(hero().getAttribute("src")).toBe(`https://api.aggro.pro/ipfs/asset/${listing.asset.unit}/files/0`);
    const thumbs = container.querySelectorAll('[data-testid="asset-media-thumbs"] img');
    expect(thumbs[0]?.getAttribute("src")).toBe(`https://api.aggro.pro/ipfs/asset/${listing.asset.unit}/thumb256`);
    expect(thumbs[1]?.getAttribute("src")).toBe(`https://api.aggro.pro/ipfs/asset/${listing.asset.unit}/files/0`);
    expect(container.innerHTML).not.toMatch(/\/ipfs\/(?!asset\/)/);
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

  // The indexer sets image = files[0].src when the metadata has no image field, and
  // dedupes an image field that is also a metadata file into files[0]; either way
  // the main media is files/0 and must play.
  describe.each([
    ["no image field (image derived from files[0])", (src: string) => ({ image: src, files: [{ src, mime: "" }] })],
    ["image field also in files (other stored form)", (src: string) => ({ image: src, files: [{ src: src.replace(gateway, `ipfs://${cid}`), mime: "" }] })],
  ])("main media is the image: %s", (_name, shape) => {
    const withMime = (src: string, mime: string) => {
      const s = shape(src);
      return { ...listing, image: s.image, files: s.files.map(f => ({ ...f, mime })) as Listing["files"] };
    };
    const unit = listing.asset.unit;
    const bare = `https://api.aggro.pro/ipfs/asset/${unit}/files/0`;

    it("plays video from files/0", () => {
      const { container } = render(<AssetMediaGallery listing={withMime(`${gateway}/v.mp4`, "video/mp4")} />);
      expect(container.querySelector('[data-testid="asset-media"] video')).toHaveAttribute("src", bare);
      expect(screen.queryByText("Media unavailable")).toBeNull();
      expect(container.innerHTML).not.toMatch(/\/ipfs\/(?!asset\/)/);
    });

    it("plays audio from files/0", () => {
      const { container } = render(<AssetMediaGallery listing={withMime(`${gateway}/a.mp3`, "audio/mpeg")} />);
      expect(container.querySelector('[data-testid="asset-media"] audio')).toHaveAttribute("src", bare);
      expect(screen.queryByText("Media unavailable")).toBeNull();
    });

    it("frames HTML from files/0/", () => {
      const { container } = render(<AssetMediaGallery listing={withMime(`${gateway}/index.html`, "text/html")} />);
      expect(container.querySelector('[data-testid="asset-media"] iframe')).toHaveAttribute("src", `${bare}/`);
    });

    it("links a model from files/0", () => {
      const { container } = render(<AssetMediaGallery listing={withMime(`${gateway}/m.glb`, "model/gltf-binary")} />);
      expect(container.querySelector('[data-testid="asset-media"] a[href]')).toHaveAttribute("href", bare);
    });
  });

  it("shows the poster and Media unavailable when the image-only video is not in the files list", () => {
    const video = `${gateway}/v.mp4`;
    const { container } = render(<AssetMediaGallery listing={{ ...listing, image: video, files: undefined }} />);
    expect(container.querySelector('[data-testid="asset-media"] video')).toBeNull();
    expect(screen.getByRole("status", { name: "Alpha unavailable" })).toHaveTextContent("Media unavailable");
    expect(container.innerHTML).not.toMatch(/\/ipfs\/(?!asset\/)/);
  });

  it("serves audio and video by the bare file URL", () => {
    const { container } = render(<AssetMediaGallery listing={files([{ src: `${gateway}/a.mp3`, mime: "audio/mpeg" }, { src: `${gateway}/v.mp4`, mime: "video/mp4" }])} />);
    fireEvent.click(screen.getAllByTestId("asset-media-thumb")[1]!);
    expect(container.querySelector('[data-testid="asset-media"] audio')).toHaveAttribute("src", `https://api.aggro.pro/ipfs/asset/${listing.asset.unit}/files/1`);
    fireEvent.click(screen.getAllByTestId("asset-media-thumb")[2]!);
    expect(container.querySelector('[data-testid="asset-media"] video')).toHaveAttribute("src", `https://api.aggro.pro/ipfs/asset/${listing.asset.unit}/files/2`);
  });

  it("shows the poster and a badge, with no frame, when the file is not in the catalogue files list", () => {
    const { container } = render(<AssetMediaGallery listing={{ ...listing, image: `${gateway}/index.html`, files: undefined }} />);
    expect(container.querySelector("iframe")).toBeNull();
    expect(container.querySelector('[data-testid="asset-media"] img')).toHaveAttribute("src", "/art/token.svg");
    expect(container.innerHTML).not.toMatch(/\/ipfs\//);
  });
});
