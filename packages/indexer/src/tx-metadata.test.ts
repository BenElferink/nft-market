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
    expect(meta.image).toBe("https://gateway.pinata.cloud/ipfs/QmQHyTn9bv71eZCDVEaaUxZiB6p4pLGQRApAsFjEBow92T");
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
    expect(meta.image).toBe("https://gateway.pinata.cloud/ipfs/QmChunk");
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
    expect(fromDatum.image).toBe("https://gateway.pinata.cloud/ipfs/QmLive");

    const fromMint = metadataFromKoiosRow({
      policy_id: policy,
      asset_name: assetName,
      minting_tx_metadata: {
        "721": { [policy]: { HoC000: { name: "Founders Coin", image: "ipfs://QmMint" } } },
      },
    });
    expect(fromMint.name).toBe("Founders Coin");
    expect(fromMint.image).toBe("https://gateway.pinata.cloud/ipfs/QmMint");
  });

  it("reads the CNFT asset object when 721 is not nested by policy", () => {
    const meta = metadataFrom721(
      {
        "721": {
          policyId: policy,
          asset: {
            url: "https://ipfs.io/ipfs",
            ipfs: "QmYNbbN83duNzfZjprXsd7yLa7hjDigQxmDzCcf7gmzppS",
            mimeType: "image/png",
            assetDescription: "A buddy",
          },
          tokens: { HoC000: "Founders Coin" },
        },
      },
      policy,
      assetName,
    );
    expect(meta.name).toBe("Founders Coin");
    expect(meta.image).toBe("https://gateway.pinata.cloud/ipfs/QmYNbbN83duNzfZjprXsd7yLa7hjDigQxmDzCcf7gmzppS");
    expect(meta.description).toBe("A buddy");
    expect(meta.files?.[0]?.mime).toBe("image/png");
  });

  it("reads a label-0 entry and an Arweave id", () => {
    const meta = metadataFrom721(
      {
        "0": {
          [policy]: {
            "Adaboy#11070": {
              Name: "Antwaine",
              ArweaveID: "ACDoh2cR4bLn4fOZyq6xcV96BjjzCdj3CTXWnhQnidQ",
            },
          },
        },
      },
      policy,
      "416461626f793131303730",
    );
    expect(meta.name).toBe("Antwaine");
    expect(meta.image).toBe("https://arweave.net/ACDoh2cR4bLn4fOZyq6xcV96BjjzCdj3CTXWnhQnidQ");
  });

  it("uses the only token title when the asset name key differs", () => {
    const meta = metadataFrom721(
      {
        "721": {
          policyId: policy,
          asset: { url: "https://gateway.pinata.cloud/ipfs/", ipfs: "QmOne" },
          tokens: { BUFFYBotPromo009: "BUFFY Bot Promo #009" },
        },
      },
      policy,
      "4255464659426f74303039",
    );
    expect(meta.name).toBe("BUFFY Bot Promo #009");
    expect(meta.image).toBe("https://gateway.pinata.cloud/ipfs/QmOne");
  });

  it("merges token registry decimals when datum lacks them", () => {
    const meta = metadataFromKoiosRow({
      policy_id: policy,
      asset_name: assetName,
      token_registry_metadata: { name: "Founders Coin", decimals: 6 },
    });
    expect(meta.decimals).toBe(6);
  });

  it("keeps datum media when the other source is empty", () => {
    const merged = preferMetadata(
      { name: "On datum", image: "https://gateway.pinata.cloud/ipfs/QmDatum" },
      {},
    );
    expect(merged).toMatchObject({ name: "On datum", image: "https://gateway.pinata.cloud/ipfs/QmDatum" });
  });
});
