"use client";

import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent, type ReactNode } from "react";
import { ChevronDown } from "lucide-react";
import { choiceKeyboard } from "@/components/ui/choice-keyboard";
import { createPortal } from "react-dom";
import { FocusScope } from "@radix-ui/react-focus-scope";
import { stackedFieldClass, stackedSegClass } from "@/components/filter-drawer";
import type { SortDir } from "@/lib/catalog-sort";

export function SearchField({
  value,
  onChange,
  placeholder,
  className = "",
  maxLength,
}: {
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
  className?: string;
  maxLength?: number;
}) {
  return (
    <input
      type="search"
      maxLength={maxLength}
      className={`search-field ${className}`.trim()}
      value={value}
      placeholder={placeholder}
      onChange={(event) => onChange(event.target.value)}
      aria-label={placeholder}
    />
  );
}

type MenuPlace = {
  top?: number;
  bottom?: number;
  left: number;
  minWidth: number;
  maxHeight: number;
};

function placeMenu(button: HTMLButtonElement): MenuPlace {
  const rect = button.getBoundingClientRect();
  const margin = 8;
  const below = window.innerHeight - rect.bottom - margin;
  const above = rect.top - margin;
  const openUp = below < 160 && above > below;
  const maxHeight = Math.max(120, Math.min(256, (openUp ? above : below) - 6));
  const minWidth = Math.max(rect.width, 136);
  const left = Math.min(Math.max(margin, rect.left), Math.max(margin, window.innerWidth - minWidth - margin));
  if (openUp) return { bottom: window.innerHeight - rect.top + 6, left, minWidth, maxHeight };
  return { top: rect.bottom + 6, left, minWidth, maxHeight };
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
  const [open, setOpen] = useState(false);
  const [place, setPlace] = useState<MenuPlace | null>(null);
  const buttonRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLUListElement>(null);
  const autoId = useId();
  const menuId = testId ? `${testId}-menu` : autoId;
  const selected = options.find((option) => option.value === value);

  function openMenu() {
    if (buttonRef.current) setPlace(placeMenu(buttonRef.current));
    setOpen(true);
  }

  useEffect(() => {
    if (!open) return;
    const placeNow = () => {
      if (buttonRef.current) setPlace(placeMenu(buttonRef.current));
    };
    placeNow();
    const onDoc = (event: MouseEvent) => {
      const target = event.target;
      if (!(target instanceof Node)) return;
      if (buttonRef.current?.contains(target) || menuRef.current?.contains(target)) return;
      setOpen(false);
    };
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.stopPropagation();
      setOpen(false);
      buttonRef.current?.focus();
    };
    document.addEventListener("mousedown", onDoc);
    window.addEventListener("keydown", onKey, true);
    window.addEventListener("resize", placeNow);
    window.addEventListener("scroll", placeNow, true);
    return () => {
      document.removeEventListener("mousedown", onDoc);
      window.removeEventListener("keydown", onKey, true);
      window.removeEventListener("resize", placeNow);
      window.removeEventListener("scroll", placeNow, true);
    };
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const current = menuRef.current?.querySelector<HTMLElement>('[role="option"][aria-selected="true"]');
    const target = current ?? menuRef.current?.querySelector<HTMLElement>('[role="option"]');
    target?.focus();
    if (typeof target?.scrollIntoView === "function") target.scrollIntoView({ block: "nearest" });
  }, [open]);

  // The menu is portalled to <body>, outside any open Radix dialog, whose scroll lock cancels wheel and touch
  // scrolling that starts outside the dialog. Keep those events from reaching its document listener.
  useEffect(() => {
    const menu = menuRef.current;
    if (!open || !place || !menu) return;
    const keep = (event: Event) => event.stopPropagation();
    menu.addEventListener("wheel", keep, { passive: true });
    menu.addEventListener("touchmove", keep, { passive: true });
    return () => {
      menu.removeEventListener("wheel", keep);
      menu.removeEventListener("touchmove", keep);
    };
  }, [open, place]);

  function onMenuKeyDown(event: ReactKeyboardEvent<HTMLUListElement>) {
    const items = [...event.currentTarget.querySelectorAll<HTMLButtonElement>('[role="option"]')];
    const index = items.indexOf(document.activeElement as HTMLButtonElement);
    if (event.key === "Tab") {
      setOpen(false);
      return;
    }
    if (event.key !== "ArrowDown" && event.key !== "ArrowUp" && event.key !== "Home" && event.key !== "End") return;
    event.preventDefault();
    const next =
      event.key === "ArrowDown"
        ? Math.min(index + 1, items.length - 1)
        : event.key === "ArrowUp"
          ? Math.max(index - 1, 0)
          : event.key === "Home"
            ? 0
            : items.length - 1;
    items[next]?.focus();
  }

  function choose(next: string) {
    onChange(next);
    setOpen(false);
    buttonRef.current?.focus();
  }

  return (
    <div
      className={
        stacked
          ? stackedFieldClass
          : "flex min-w-0 items-center gap-2 text-sm text-muted"
      }
    >
      <span className="shrink-0" aria-hidden="true">
        {label}
      </span>
      <button
        ref={buttonRef}
        type="button"
        className={stacked ? "tool-select w-full min-w-0" : "tool-select shrink-0"}
        data-testid={testId}
        data-value={value}
        aria-label={`${label}, ${selected?.label ?? value}`}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={menuId}
        onClick={() => {
          if (open) {
            setOpen(false);
            return;
          }
          openMenu();
        }}
        onKeyDown={(event) => {
          if (open || (event.key !== "ArrowDown" && event.key !== "ArrowUp")) return;
          event.preventDefault();
          openMenu();
        }}
      >
        <span className={stacked ? "grid min-w-0 flex-1 text-left" : "grid text-left"}>
          {stacked
            ? null
            : options.map((option) => (
                <span key={`${option.label}:${option.value}`} className="invisible col-start-1 row-start-1 whitespace-nowrap" aria-hidden="true">
                  {option.label}
                </span>
              ))}
          <span className="col-start-1 row-start-1 truncate">{selected?.label ?? value}</span>
        </span>
        <ChevronDown className="tool-select-chevron" aria-hidden="true" />
      </button>
      {open && place
        ? createPortal(
            <FocusScope asChild trapped loop>
              <ul
                ref={menuRef}
                id={menuId}
                role="listbox"
                aria-label={label}
                data-testid={testId ? `${testId}-menu` : undefined}
                className="glass-strong animate-pop tool-select-menu rounded-[var(--radius-control)]"
                style={{
                  pointerEvents: "auto",
                  top: place.top,
                  bottom: place.bottom,
                  left: place.left,
                  minWidth: place.minWidth,
                  maxHeight: place.maxHeight,
                }}
                onKeyDown={onMenuKeyDown}
              >
                {options.map((option) => (
                  <li key={`${option.label}:${option.value}`} role="none">
                    <button
                      type="button"
                      role="option"
                      aria-selected={option.value === value}
                      className="tool-select-option min-h-11"
                      onClick={() => choose(option.value)}
                    >
                      {option.label}
                    </button>
                  </li>
                ))}
              </ul>
            </FocusScope>,
            document.body,
          )
        : null}
    </div>
  );
}

export function SortDirToggle({
  value,
  onChange,
  testId,
  label = "Direction",
  stacked = false,
}: {
  value: SortDir;
  onChange: (dir: SortDir) => void;
  testId?: string;
  label?: string;
  stacked?: boolean;
}) {
  const seg = (
    <div
      className={stacked ? stackedSegClass : "seg shrink-0"}
      role="radiogroup"
      onKeyDown={choiceKeyboard}
      aria-label={label}
      data-testid={testId}
      data-dir={value}
    >
      <button
        type="button"
        role="radio"
        aria-checked={value === "asc"}
        tabIndex={value === "asc" ? 0 : -1}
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
        tabIndex={value === "desc" ? 0 : -1}
        data-active={value === "desc"}
        data-dir="desc"
        onClick={() => onChange("desc")}
      >
        Desc
      </button>
    </div>
  );
  if (!stacked) return seg;
  return (
    <div className={stackedFieldClass}>
      <span className="shrink-0" aria-hidden="true">
        {label}
      </span>
      {seg}
    </div>
  );
}

export function DeskTools({
  query,
  onQuery,
  placeholder,
  actions,
  maxLength,
}: {
  query: string;
  onQuery: (value: string) => void;
  placeholder: string;
  actions?: ReactNode;
  maxLength?: number;
}) {
  return (
    <div className="flex items-center gap-2">
      <SearchField value={query} onChange={onQuery} placeholder={placeholder} maxLength={maxLength} className="min-w-0 flex-1" />
      {actions}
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
