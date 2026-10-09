import { fetchMediaObject, persistMediaObject } from "@aggro/indexer";

const files = new Map<string, { bytes: Uint8Array; contentType: string }>();

export function putMedia(id: string, bytes: Uint8Array, contentType: string) {
  files.set(id, { bytes, contentType });
  void persistMediaObject(id, { bytes, contentType }).catch(() => undefined);
}

export async function saveMedia(id: string, bytes: Uint8Array, contentType: string) {
  files.set(id, { bytes, contentType });
  try {
    await persistMediaObject(id, { bytes, contentType });
  } catch {
    // The in-process map still holds the file when Postgres is unset or unreachable.
  }
}

export function getMedia(id: string) {
  return files.get(id);
}

export async function readMedia(id: string) {
  const local = files.get(id);
  if (local) return local;
  try {
    const remote = await fetchMediaObject(id);
    if (!remote?.bytes) return undefined;
    const stored = { bytes: remote.bytes, contentType: remote.contentType };
    files.set(id, stored);
    return stored;
  } catch {
    return undefined;
  }
}

export function newMediaId(): string {
  return crypto.randomUUID();
}
