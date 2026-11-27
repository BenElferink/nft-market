"use client";

import { useMemo } from "react";
import type { Venue } from "@aggro/types";
import { VENUE_LABEL, VENUE_FILTER_ORDER, matchesVenue } from "@aggro/types";
import { ToolSelect } from "@/components/desk-tools";

const ALL_VENUES = "all";

function venueValue(value?: Venue): string {
  return value ?? ALL_VENUES;
}

export function VenueFilter({
  value,
  onChange,
  venues = VENUE_FILTER_ORDER,
  testId = "venue-filter",
  label = "Venue",
  className = "shrink-0",
  stacked = false,
}: {
  value?: Venue;
  onChange: (venue?: Venue) => void;
  venues?: readonly Venue[];
  testId?: string;
  label?: string;
  className?: string;
  stacked?: boolean;
}) {
  const options = useMemo(
    () => [
      { value: ALL_VENUES, label: "All" },
      ...venues
        .map((venue) => ({ value: venue, label: VENUE_LABEL[venue] }))
        .sort((a, b) => a.label.localeCompare(b.label, "en", { sensitivity: "base" })),
    ],
    [venues],
  );

  return (
    <div className={className} data-testid={`${testId}-wrap`}>
      <ToolSelect
        label={label}
        value={venueValue(value)}
        onChange={(next) => onChange(next === ALL_VENUES ? undefined : (next as Venue))}
        options={options}
        testId={testId}
        stacked={stacked}
      />
    </div>
  );
}

export { matchesVenue };
