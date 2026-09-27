import { describe, expect, it } from "vitest";
import { metadataFrom721, metadataFromKoiosRow, preferMetadata } from "./tx-metadata.ts";

const policy = "01ef3d1ce227d3eaf1403fe9a3c773d0aef7cefce119913ee9d4ef3b";
const assetName = "486f43303030";

describe("CIP-25 mint metadata", () => {
  it("reads name and image from label 721", () => {
    const meta = metadataFrom721(
      {
        "721": {
          [policy]: {
            HoC000: {
              name: "Founders Coin",
              image: "ipfs://QmQHyTn9bv71eZCDVEaaUxZiB6p4pLGQRApAsFjEBow92T",
              description: "A coin",
            },
          },
        },
      },
      policy,
      assetName,
    );
    expect(meta.name).toBe("Founders Coin");
    expect(meta.image).toBe("https://ipfs.io/ipfs/QmQHyTn9bv71eZCDVEaaUxZiB6p4pLGQRApAsFjEBow92T");
    expect(meta.description).toBe("A coin");
  });

  it("joins a chunked image inside the asset entry", () => {
    const meta = metadataFrom721(
      {
        "721": {
          [policy]: {
            HoC000: { name: "Founders Coin", image: ["ipfs://", "QmChunk"] },
          },
        },
      },
      policy,
      assetName,
    );
    expect(meta.image).toBe("https://ipfs.io/ipfs/QmChunk");
  });

  it("prefers CIP-68 media and falls back to the mint transaction", () => {
    const fromDatum = metadataFromKoiosRow({
      policy_id: policy,
      asset_name: assetName,
      cip68_metadata: { name: "Live", image: "ipfs://QmLive" },
      minting_tx_metadata: {
        "721": { [policy]: { HoC000: { name: "Mint", image: "ipfs://QmMint" } } },
      },
    });
    expect(fromDatum.name).toBe("Live");
    expect(fromDatum.image).toBe("https://ipfs.io/ipfs/QmLive");

    const fromMint = metadataFromKoiosRow({
      policy_id: policy,
      asset_name: assetName,
      minting_tx_metadata: {
        "721": { [policy]: { HoC000: { name: "Founders Coin", image: "ipfs://QmMint" } } },
      },
    });
    expect(fromMint.name).toBe("Founders Coin");
    expect(fromMint.image).toBe("https://ipfs.io/ipfs/QmMint");
  });

  it("keeps datum media when the other source is empty", () => {
    const merged = preferMetadata(
      { name: "On datum", image: "https://ipfs.io/ipfs/QmDatum" },
      {},
    );
    expect(merged).toMatchObject({ name: "On datum", image: "https://ipfs.io/ipfs/QmDatum" });
  });
});
