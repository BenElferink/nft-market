"use client";

import { choiceKeyboard } from "@/components/ui/choice-keyboard";
import { useTheme } from "next-themes";
import { useSyncExternalStore } from "react";
import { resolveTheme, THEME_STORAGE_KEY, type ThemePreference } from "@aggro/types";

const OPTIONS: { id: ThemePreference; label: string }[] = [
  { id: "system", label: "System" },
  { id: "dark", label: "Dark" },
  { id: "light", label: "Light" },
];

const listeners = new Set<() => void>();

function emitTheme() {
  for (const listener of listeners) listener();
}

function subscribeTheme(onStoreChange: () => void) {
  listeners.add(onStoreChange);
  window.addEventListener("storage", onStoreChange);
  return () => {
    listeners.delete(onStoreChange);
    window.removeEventListener("storage", onStoreChange);
  };
}

function readStoredTheme(): ThemePreference {
  try {
    const stored = localStorage.getItem(THEME_STORAGE_KEY);
    if (stored === "light" || stored === "dark" || stored === "system") return stored;
  } catch {
    /* private mode */
  }
  return "system";
}

function paint(pref: ThemePreference) {
  try {
    localStorage.setItem(THEME_STORAGE_KEY, pref);
  } catch {
    /* private mode */
  }
  const media = typeof window.matchMedia === "function" ? window.matchMedia.bind(window) : null;
  const resolved = resolveTheme(pref === "system" ? null : pref, media);
  const root = document.documentElement;
  root.classList.remove("light", "dark");
  root.classList.add(resolved);
  root.style.colorScheme = resolved;
  emitTheme();
}

export function ThemeToggle() {
  const { setTheme } = useTheme();
  const current = useSyncExternalStore(subscribeTheme, readStoredTheme, () => "system");

  return (
    <div
      role="radiogroup"
      onKeyDown={choiceKeyboard}
      aria-label="Color mode"
      className="theme-toggle-control inline-flex rounded-[var(--radius-control)] border border-border bg-[var(--glass)] p-0.5 text-xs backdrop-blur-xl"
    >
      {OPTIONS.map((opt) => {
        const selected = current === opt.id;
        return (
          <button
            key={opt.id}
            type="button"
            role="radio"
            aria-checked={selected}
            tabIndex={selected ? 0 : -1}
            data-theme-option={opt.id}
            className={`rounded-[var(--radius-control)] px-2.5 py-1 ${
              selected ? "bg-accent font-medium text-accent-ink" : "text-muted hover:text-foreground"
            }`}
            onClick={() => {
              setTheme(opt.id);
              paint(opt.id);
            }}
          >
            {opt.label}
          </button>
        );
      })}
    </div>
  );
}
