import { describe, expect, it } from "vitest";
import { shortAddr, walletPath } from "./address";

describe("shortAddr", () => {
  it("keeps short strings and truncates Cardano addresses like the wallet button", () => {
    expect(shortAddr("addr_offeror")).toBe("addr_offeror");
    expect(shortAddr("addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh")).toBe(
      "addr1q9p…tazkyh",
    );
    expect(
      walletPath(
        "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
      ),
    ).toBe(
      "/wallet/cardano/addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
    );
    expect(shortAddr("")).toBe("");
    expect(shortAddr("15-char-address")).toBe("15-char-address");
    expect(shortAddr("16-char-address!")).toBe("16-char-…dress!");
    expect(walletPath("addr/odd?x")).toBe("/wallet/cardano/addr%2Fodd%3Fx");
  });
});
