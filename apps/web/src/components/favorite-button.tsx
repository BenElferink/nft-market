"use client";

import type { ChainId } from "@aggro/types";
import { resolveChain } from "@aggro/types";
import { useFavorites } from "@/lib/favorites";

function HeartIcon({ filled }: { filled: boolean }) {
  return (
    <svg viewBox="0 0 24 24" aria-hidden="true" className={`h-4 w-4 ${filled ? "text-accent" : ""}`}>
      <path
        d="M12 20.2s-6.6-4.1-6.6-8.6C5.4 8.6 7.1 7 9.3 7c1.2 0 2.2.6 2.7 1.5.5-.9 1.5-1.5 2.7-1.5 2.2 0 3.9 1.6 3.9 4.6 0 4.5-6.6 8.6-6.6 8.6z"
        fill={filled ? "currentColor" : "none"}
        stroke="currentColor"
        strokeWidth="1.6"
        strokeLinejoin="round"
      />
    </svg>
  );
}

export function FavoriteButton({ chain, unit }: { chain?: ChainId; unit: string }) {
  const desk = resolveChain(chain);
  const { isFavorite, toggle } = useFavorites();
  const on = isFavorite(desk, unit);
  return (
    <button
      type="button"
      data-testid="asset-favorite"
      aria-pressed={on}
      aria-label={on ? "Remove from favorites" : "Add to favorites"}
      className="btn-ghost shrink-0 px-2.5 py-2"
      onClick={() => toggle({ chain: desk, unit })}
    >
      <HeartIcon filled={on} />
    </button>
  );
}
