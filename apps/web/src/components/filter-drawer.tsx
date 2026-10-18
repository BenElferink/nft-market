"use client";

import { SlidersHorizontal } from "lucide-react";
import { choiceKeyboard } from "@/components/ui/choice-keyboard";
import type { ReactNode } from "react";
import { Drawer } from "@/components/drawer";
import { Button, IconButton } from "@/components/ui/button";

export function FilterIcon({ className = "h-[1.125rem] w-[1.125rem]" }: { className?: string }) {
  return <SlidersHorizontal className={className} aria-hidden="true" />;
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
    <IconButton
      className="relative"
      data-testid={testId}
      label={activeCount > 0 ? `${label}, ${activeCount} active` : label}
      aria-haspopup="dialog"
      onClick={onClick}
    >
      <FilterIcon />
      {activeCount > 0 ? (
        <span className="absolute -right-0.5 -top-0.5 flex h-4 min-w-4 items-center justify-center rounded-full bg-accent px-1 text-[10px] font-semibold tabular text-accent-foreground">
          {activeCount}
        </span>
      ) : null}
    </IconButton>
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
      <div className={stackedSegClass} role="radiogroup" onKeyDown={choiceKeyboard} aria-label={label} data-testid={testId}>
        {TIME_RANGES.map((item) => (
          <button
            key={item.days}
            type="button"
            role="radio"
            aria-checked={value === item.days}
            tabIndex={value === item.days ? 0 : -1}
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
  children,
  onClear,
  clearDisabled = true,
  testId = "filters-drawer",
}: {
  open: boolean;
  onClose: () => void;
  title?: string;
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
      testId={testId}
      footer={
        onClear ? (
          <div className="flex gap-2">
            <Button
              type="button"
              className="flex-1 rounded-[var(--radius-control)] px-4 py-2.5 text-sm"
              disabled={clearDisabled}
              onClick={onClear}
            >
              Clear
            </Button>
            <Button
              type="button"
              variant="primary"
              className="flex-1 rounded-[var(--radius-control)] px-4 py-2.5 text-sm"
              onClick={onClose}
            >
              Done
            </Button>
          </div>
        ) : (
          <Button
            type="button"
            variant="primary"
            className="w-full rounded-[var(--radius-control)] px-4 py-2.5 text-sm"
            onClick={onClose}
          >
            Done
          </Button>
        )
      }
    >
      <div className="space-y-4">{children}</div>
    </Drawer>
  );
}
