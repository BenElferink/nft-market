"use client";

import { useEffect, useId, useRef, useState } from "react";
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
  const gradientId = `heart-fill-${useId().replace(/:/g, "")}`;

  return (
    <span
      key={popKey}
      className={
        popKey > 0 && filled ? "inline-flex animate-heart-inflate" : "inline-flex"
      }
    >
      <svg viewBox="0 0 24 24" aria-hidden="true" className="h-5 w-5">
        {filled ? (
          <defs>
            <linearGradient
              id={gradientId}
              x1="4"
              y1="3"
              x2="20"
              y2="21"
              gradientUnits="userSpaceOnUse"
            >
              <stop offset="0%" stopColor="#ff7a96" />
              <stop offset="45%" stopColor="#f43f5e" />
              <stop offset="100%" stopColor="#be123c" />
            </linearGradient>
          </defs>
        ) : null}
        <path
          d="M19 14c1.49-1.46 3-3.21 3-5.5A5.5 5.5 0 0 0 16.5 3c-1.76 0-3 .5-4.5 2-1.5-1.5-2.74-2-4.5-2A5.5 5.5 0 0 0 2 8.5c0 2.29 1.51 4.04 3 5.5l7 7Z"
          fill={filled ? `url(#${gradientId})` : "none"}
          stroke={filled ? "#9f1239" : "currentColor"}
          strokeWidth="1.6"
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      </svg>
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
