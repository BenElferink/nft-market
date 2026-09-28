"use client";

import { useCallback, useSyncExternalStore } from "react";
import type { ChainId } from "@aggro/types";
import { parseChainParam } from "@aggro/types";
import { useWalletSession } from "@/components/wallet-session";

const STORAGE_KEY = "aggro-favorites";
export const FAVORITE_LIMIT = 100;

export type FavoriteAsset = {
  chain: ChainId;
  unit: string;
  savedAt: number;
};

const EMPTY: Record<string, FavoriteAsset[]> = {};
const NO_FAVORITES: FavoriteAsset[] = [];

let snapshot: Record<string, FavoriteAsset[]> = EMPTY;
let loaded = false;
const listeners = new Set<() => void>();

export function favoriteIdentity(session: {
  stakeAddress?: string | null;
  address?: string | null;
}): string | null {
  const raw = session.stakeAddress?.trim() || session.address?.trim() || "";
  return raw ? raw.toLowerCase() : null;
}

export function parseFavoriteBook(raw: string | null): Record<string, FavoriteAsset[]> {
  if (!raw) return {};
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    return {};
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) return {};
  const book: Record<string, FavoriteAsset[]> = {};
  for (const [identity, rows] of Object.entries(parsed)) {
    if (!identity || !Array.isArray(rows)) continue;
    const assets: FavoriteAsset[] = [];
    for (const row of rows) {
      if (!row || typeof row !== "object") continue;
      const record = row as { chain?: unknown; unit?: unknown; savedAt?: unknown };
      const chain = typeof record.chain === "string" ? parseChainParam(record.chain) : undefined;
      const unit = typeof record.unit === "string" ? record.unit.trim().toLowerCase() : "";
      const savedAt = typeof record.savedAt === "number" ? record.savedAt : 0;
      if (!chain || !/^[0-9a-f]{8,256}$/.test(unit)) continue;
      assets.push({ chain, unit, savedAt });
      if (assets.length >= FAVORITE_LIMIT) break;
    }
    if (assets.length) book[identity.toLowerCase()] = assets;
  }
  return book;
}

export function toggleFavorite(
  book: Record<string, FavoriteAsset[]>,
  identity: string,
  asset: { chain: ChainId; unit: string },
  savedAt = Date.now(),
): Record<string, FavoriteAsset[]> {
  const key = identity.toLowerCase();
  const unit = asset.unit.trim().toLowerCase();
  const current = book[key] ?? [];
  const exists = current.some((row) => row.chain === asset.chain && row.unit === unit);
  const next = exists
    ? current.filter((row) => !(row.chain === asset.chain && row.unit === unit))
    : [{ chain: asset.chain, unit, savedAt }, ...current].slice(0, FAVORITE_LIMIT);
  const bookNext = { ...book };
  if (next.length) bookNext[key] = next;
  else delete bookNext[key];
  return bookNext;
}

function emit(): void {
  for (const listener of listeners) listener();
}

function loadBook(): void {
  if (loaded || typeof window === "undefined") return;
  loaded = true;
  snapshot = parseFavoriteBook(window.localStorage.getItem(STORAGE_KEY));
}

function persist(book: Record<string, FavoriteAsset[]>): void {
  snapshot = book;
  loaded = true;
  if (typeof window !== "undefined") {
    window.localStorage.setItem(STORAGE_KEY, JSON.stringify(book));
  }
  emit();
}

function subscribe(listener: () => void): () => void {
  loadBook();
  listeners.add(listener);
  const onStorage = (event: StorageEvent) => {
    if (event.key && event.key !== STORAGE_KEY) return;
    snapshot = parseFavoriteBook(window.localStorage.getItem(STORAGE_KEY));
    loaded = true;
    listener();
  };
  window.addEventListener("storage", onStorage);
  return () => {
    listeners.delete(listener);
    window.removeEventListener("storage", onStorage);
  };
}

function getSnapshot(): Record<string, FavoriteAsset[]> {
  loadBook();
  return snapshot;
}

function getServerSnapshot(): Record<string, FavoriteAsset[]> {
  return EMPTY;
}

export function resetFavoriteStore(): void {
  snapshot = EMPTY;
  loaded = false;
  if (typeof window !== "undefined") window.localStorage.removeItem(STORAGE_KEY);
  emit();
}

export function useFavorites() {
  const session = useWalletSession();
  const book = useSyncExternalStore(subscribe, getSnapshot, getServerSnapshot);
  const identity = session.isConnected ? favoriteIdentity(session) : null;
  const items = identity ? (book[identity] ?? NO_FAVORITES) : NO_FAVORITES;

  const isFavorite = useCallback(
    (chain: ChainId, unit: string) =>
      items.some((row) => row.chain === chain && row.unit === unit.trim().toLowerCase()),
    [items],
  );

  const toggle = useCallback(
    (asset: { chain: ChainId; unit: string }) => {
      if (!identity) {
        session.openConnect({ chain: asset.chain });
        return;
      }
      persist(toggleFavorite(getSnapshot(), identity, asset));
    },
    [identity, session],
  );

  return { items, isFavorite, toggle, connected: Boolean(identity) };
}
