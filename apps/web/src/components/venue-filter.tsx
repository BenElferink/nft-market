"use client";

import type { Venue } from "@aggro/types";
import { VENUE_LABEL, VENUE_ORDER, matchesVenue } from "@aggro/types";

export function VenueFilter({
  value,
  onChange,
  venues = VENUE_ORDER,
  testId = "venue-filter",
  label = "Venue",
  className = "seg shrink-0",
}: {
  value?: Venue;
  onChange: (venue?: Venue) => void;
  venues?: readonly Venue[];
  testId?: string;
  label?: string;
  className?: string;
}) {
  return (
    <div className={className} role="radiogroup" aria-label={label} data-testid={testId}>
      <button
        type="button"
        role="radio"
        aria-checked={!value}
        data-active={!value}
        data-testid={`${testId}-all`}
        onClick={() => onChange(undefined)}
      >
        All
      </button>
      {venues.map((venue) => (
        <button
          key={venue}
          type="button"
          role="radio"
          aria-checked={value === venue}
          data-active={value === venue}
          data-testid={`${testId}-${venue}`}
          onClick={() => onChange(venue)}
        >
          {VENUE_LABEL[venue]}
        </button>
      ))}
    </div>
  );
}

export { matchesVenue };
