import { describe, expect, it } from "vitest";
import { SERVICE_ADDRESS } from "@aggro/types";
import { isCollectionOwner } from "./owner";

describe("owner gate", () => {
  it("allows only the current owner address", () => {
    expect(isCollectionOwner(null, SERVICE_ADDRESS)).toBe(false);
    expect(isCollectionOwner(SERVICE_ADDRESS, SERVICE_ADDRESS)).toBe(true);
    expect(isCollectionOwner("addr1other", SERVICE_ADDRESS)).toBe(false);
  });

  it("treats another payment address of the same stake as the owner", () => {
    const sibling =
      "addr1qxfrw3lmvlpsvemjpgmkqkwtkzv8wueggf9aavvzyt2akpw7nsavexls6g59x007aucn2etqp2q4rd0929z2ukcn78fsy4cypg";
    expect(isCollectionOwner(sibling, SERVICE_ADDRESS)).toBe(true);
  });
});
