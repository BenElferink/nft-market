import { expect, it } from "vitest";
import vectors from "../../../../backend/testdata/parity/signed-messages.json";
import { collectionResyncMessage, collectionSettingsMessage, collectionUploadMessage } from "./collection-messages";

it("matches the same exact UTF-8 signed payload vectors verified by Go for all owner writes", () => {
  for (const vector of vectors) {
    const input = vector.input;
    let message: string;
    if (vector.kind === "settings") message = collectionSettingsMessage(input as Parameters<typeof collectionSettingsMessage>[0]);
    else if (vector.kind === "resync") message = collectionResyncMessage(input.chain, input.policyId, input.timestamp);
    else message = collectionUploadMessage(input.chain, input.policyId, input.kind!, input.hash!, input.timestamp);
    expect(message).toBe(vector.message);
    expect([...new TextEncoder().encode(message)].map(byte => byte.toString(16).padStart(2, "0")).join("")).toBe(vector.hex);
  }
});
