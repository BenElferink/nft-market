import { describe, expect, it } from "vitest";
import { favoriteIdentity, parseFavoriteBook, toggleFavorite } from "./favorites";

const unit = `${"a".repeat(56)}01`;

describe("favorite wallet book", () => {
  it("keys a wallet by its stake address", () => {
    expect(favoriteIdentity({ stakeAddress: "stake1uABC", address: "addr1pay" })).toBe("stake1uabc");
    expect(favoriteIdentity({ address: "addr1Pay" })).toBe("addr1pay");
    expect(favoriteIdentity({})).toBeNull();
  });

  it("toggles one asset and ignores a bad saved row", () => {
    const added = toggleFavorite({}, "stake1uabc", { chain: "cardano", unit }, 10);
    expect(added.stake1uabc).toEqual([{ chain: "cardano", unit, savedAt: 10 }]);
    const removed = toggleFavorite(added, "stake1uabc", { chain: "cardano", unit: unit.toUpperCase() });
    expect(removed.stake1uabc).toBeUndefined();
    expect(parseFavoriteBook(JSON.stringify({ stake1uabc: [{ chain: "nope", unit, savedAt: 1 }] }))).toEqual({});
  });
});
