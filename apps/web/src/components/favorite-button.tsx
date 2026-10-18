"use client";

import { Heart } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import type { ChainId } from "@aggro/types";
import { resolveChain } from "@aggro/types";
import { useFavorites } from "@/lib/favorites";

function HeartIcon({
  filled,
  popKey,
}: {
  filled: boolean;
  popKey: number;
}) {
  return (
    <span
      key={popKey}
      className={
        popKey > 0 && filled ? "inline-flex animate-heart-inflate" : "inline-flex"
      }
    >
      <Heart aria-hidden="true" className={`h-5 w-5 ${filled ? "text-danger" : ""}`} fill={filled ? "currentColor" : "none"} data-filled={filled} />
    </span>
  );
}

export function FavoriteButton({
  chain,
  unit,
}: {
  chain?: ChainId;
  unit: string;
}) {
  const desk = resolveChain(chain);
  const { isFavorite, toggle } = useFavorites();
  const on = isFavorite(desk, unit);
  const wasFilled = useRef(false);
  const [popKey, setPopKey] = useState(0);
  const inflating = popKey > 0 && on;

  useEffect(() => {
    if (!on) {
      wasFilled.current = false;
      return;
    }
    if (wasFilled.current) return;
    wasFilled.current = true;
    setPopKey((key) => key + 1);
  }, [on]);

  return (
    <button
      type="button"
      data-testid="asset-favorite"
      aria-pressed={on}
      aria-label={on ? "Remove from favorites" : "Add to favorites"}
      className={`btn-ghost shrink-0 overflow-visible p-2 ${inflating ? "relative z-10" : ""}`}
      onClick={() => toggle({ chain: desk, unit })}
    >
      <HeartIcon filled={on} popKey={popKey} />
    </button>
  );
}
