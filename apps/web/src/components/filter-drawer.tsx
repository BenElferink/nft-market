"use client";

import type { ReactNode } from "react";
import { Drawer } from "@/components/drawer";

export function FilterIcon({ className = "h-[1.125rem] w-[1.125rem]" }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={className} aria-hidden="true">
      <path
        d="M4 6h16M7 12h10M10 18h4"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.75"
        strokeLinecap="round"
      />
      <circle cx="6" cy="6" r="1.75" fill="currentColor" />
      <circle cx="14" cy="12" r="1.75" fill="currentColor" />
      <circle cx="11" cy="18" r="1.75" fill="currentColor" />
    </svg>
  );
}

export function FilterButton({
  onClick,
  activeCount = 0,
  testId = "filters-open",
  label = "Filters",
}: {
  onClick: () => void;
  activeCount?: number;
  testId?: string;
  label?: string;
}) {
  return (
    <button
      type="button"
      className="btn-ghost relative shrink-0 rounded-full p-2.5"
      data-testid={testId}
      aria-label={activeCount > 0 ? `${label}, ${activeCount} active` : label}
      aria-haspopup="dialog"
      onClick={onClick}
    >
      <FilterIcon />
      {activeCount > 0 ? (
        <span className="absolute -right-0.5 -top-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-accent px-1 text-[10px] font-semibold tabular text-accent-foreground">
          {activeCount}
        </span>
      ) : null}
    </button>
  );
}

export const stackedFieldClass = "flex min-w-0 w-full flex-col gap-1.5 text-sm text-muted";

export const stackedSegClass = "seg seg-field w-full";

export function FilterField({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className={stackedFieldClass}>
      <span className="shrink-0" aria-hidden="true">
        {label}
      </span>
      {children}
    </div>
  );
}

export const TIME_RANGES = [
  { days: 1, label: "24h" },
  { days: 7, label: "7d" },
  { days: 30, label: "30d" },
  { days: 90, label: "90d" },
] as const;

export function TimeRangeFilter<T extends number>({
  value,
  onChange,
  label = "Time range",
  testId = "time-range",
}: {
  value: T;
  onChange: (value: T) => void;
  label?: string;
  testId?: string;
}) {
  return (
    <FilterField label={label}>
      <div className={stackedSegClass} role="radiogroup" aria-label={label} data-testid={testId}>
        {TIME_RANGES.map((item) => (
          <button
            key={item.days}
            type="button"
            role="radio"
            aria-checked={value === item.days}
            data-active={value === item.days}
            onClick={() => onChange(item.days as T)}
          >
            {item.label}
          </button>
        ))}
      </div>
    </FilterField>
  );
}

export function FilterDrawerSection({
  children,
  divided = true,
}: {
  children: ReactNode;
  divided?: boolean;
}) {
  return (
    <div className={`space-y-4 ${divided ? "border-t border-border pt-4" : ""}`}>{children}</div>
  );
}

export function FilterDrawer({
  open,
  onClose,
  title = "Filters",
  kicker,
  children,
  onClear,
  clearDisabled = true,
  testId = "filters-drawer",
}: {
  open: boolean;
  onClose: () => void;
  title?: string;
  kicker?: string;
  children: ReactNode;
  onClear?: () => void;
  clearDisabled?: boolean;
  testId?: string;
}) {
  return (
    <Drawer
      open={open}
      onClose={onClose}
      title={title}
      kicker={kicker}
      testId={testId}
      footer={
        onClear ? (
          <div className="flex gap-2">
            <button
              type="button"
              className="btn-ghost flex-1 rounded-full px-4 py-2.5 text-sm"
              disabled={clearDisabled}
              onClick={onClear}
            >
              Clear
            </button>
            <button
              type="button"
              className="btn-primary flex-1 rounded-full px-4 py-2.5 text-sm"
              onClick={onClose}
            >
              Done
            </button>
          </div>
        ) : (
          <button
            type="button"
            className="btn-primary w-full rounded-full px-4 py-2.5 text-sm"
            onClick={onClose}
          >
            Done
          </button>
        )
      }
    >
      <div className="space-y-4">{children}</div>
    </Drawer>
  );
}
