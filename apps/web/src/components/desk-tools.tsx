"use client";

import { useMemo, useState, type ReactNode } from "react";
import type { SortDir } from "@/lib/catalog-sort";

export function SearchField({
  value,
  onChange,
  placeholder,
}: {
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
}) {
  return (
    <input
      type="search"
      className="search-field"
      value={value}
      placeholder={placeholder}
      onChange={(event) => onChange(event.target.value)}
      aria-label={placeholder}
    />
  );
}

export function ToolSelect({
  label,
  value,
  onChange,
  options,
  testId,
  stacked = false,
}: {
  label: string;
  value: string;
  onChange: (value: string) => void;
  options: readonly { value: string; label: string }[];
  testId?: string;
  stacked?: boolean;
}) {
  return (
    <label
      className={
        stacked
          ? "flex min-w-0 flex-col gap-1.5 text-sm text-muted"
          : "flex min-w-0 items-center gap-2 text-sm text-muted"
      }
    >
      <span className="shrink-0">{label}</span>
      <select
        className={stacked ? "tool-select w-full min-w-0" : "tool-select"}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        aria-label={label}
        data-testid={testId}
      >
        {options.map((option) => (
          <option key={option.value} value={option.value}>
            {option.label}
          </option>
        ))}
      </select>
    </label>
  );
}

export function SortDirToggle({
  value,
  onChange,
  testId,
}: {
  value: SortDir;
  onChange: (dir: SortDir) => void;
  testId?: string;
}) {
  return (
    <div className="seg shrink-0" role="radiogroup" aria-label="Sort direction" data-testid={testId} data-dir={value}>
      <button
        type="button"
        role="radio"
        aria-checked={value === "asc"}
        data-active={value === "asc"}
        data-dir="asc"
        onClick={() => onChange("asc")}
      >
        Asc
      </button>
      <button
        type="button"
        role="radio"
        aria-checked={value === "desc"}
        data-active={value === "desc"}
        data-dir="desc"
        onClick={() => onChange("desc")}
      >
        Desc
      </button>
    </div>
  );
}

export function DeskTools({
  query,
  onQuery,
  placeholder,
  children,
}: {
  query: string;
  onQuery: (value: string) => void;
  placeholder: string;
  children?: ReactNode;
}) {
  return (
    <div className="flex flex-col gap-3 lg:flex-row lg:items-center">
      <div className="min-w-0 flex-1">
        <SearchField value={query} onChange={onQuery} placeholder={placeholder} />
      </div>
      {children ? <div className="flex flex-wrap items-center gap-2">{children}</div> : null}
    </div>
  );
}

export function useTextFilter<T>(items: T[], query: string, haystack: (item: T) => string): T[] {
  return useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) return items;
    return items.filter((item) => haystack(item).toLowerCase().includes(needle));
  }, [items, query, haystack]);
}

export function useDeskQuery() {
  return useState("");
}
