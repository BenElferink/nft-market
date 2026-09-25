import { describe, expect, it } from "vitest";
import { DEFAULT_COLLECTION_OWNER } from "@aggro/types";
import { isCollectionOwner } from "./owner";

describe("owner gate", () => {
  it("allows only the current owner address", () => {
    expect(isCollectionOwner(null, DEFAULT_COLLECTION_OWNER)).toBe(false);
    expect(isCollectionOwner(DEFAULT_COLLECTION_OWNER, DEFAULT_COLLECTION_OWNER)).toBe(true);
    expect(isCollectionOwner("addr1other", DEFAULT_COLLECTION_OWNER)).toBe(false);
  });

  it("treats another payment address of the same stake as the owner", () => {
    const sibling =
      "addr1qx46h2at4w46h2at4w46h2at4w46h2at4w46h2at4w46h2a4guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqjhwqll";
    expect(isCollectionOwner(sibling, DEFAULT_COLLECTION_OWNER)).toBe(true);
  });
});
