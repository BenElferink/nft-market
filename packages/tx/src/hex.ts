export function hexToBytes(hex: string): Uint8Array {
  const raw = hex.trim().toLowerCase().replace(/^0x/, "");
  if (!raw || raw.length % 2 !== 0 || /[^0-9a-f]/.test(raw)) {
    throw new Error("invalid hex");
  }
  const bytes = new Uint8Array(raw.length / 2);
  for (let i = 0; i < bytes.length; i += 1) {
    bytes[i] = Number.parseInt(raw.slice(i * 2, i * 2 + 2), 16);
  }
  return bytes;
}

export function bytesToHex(bytes: Uint8Array): string {
  let out = "";
  for (const value of bytes) out += value.toString(16).padStart(2, "0");
  return out;
}

export function splitUnit(unit: string): { policyId: string; assetName: string } {
  const raw = unit.trim().toLowerCase();
  if (raw.length < 56) {
    throw new Error("asset unit is missing a policy id");
  }
  return { policyId: raw.slice(0, 56), assetName: raw.slice(56) };
}
