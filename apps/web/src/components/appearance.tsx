"use client";

import { useSyncExternalStore } from "react";
import { Sparkles } from "lucide-react";
import { Button } from "@/components/ui/button";

export const AMBIENCE_STORAGE_KEY = "aggro:ambience:v1";
const CHANGE = "aggro:appearance";
let fallback: boolean | undefined;

function subscribe(callback: () => void) {
  const onStorage = () => {
    fallback = undefined;
    callback();
  };
  window.addEventListener("storage", onStorage);
  window.addEventListener(CHANGE, callback);
  return () => {
    window.removeEventListener("storage", onStorage);
    window.removeEventListener(CHANGE, callback);
  };
}

function snapshot() {
  if (fallback !== undefined) return fallback;
  try {
    return localStorage.getItem(AMBIENCE_STORAGE_KEY) !== "off";
  } catch {
    return true;
  }
}

export function useAmbience() {
  return useSyncExternalStore(subscribe, snapshot, () => true);
}

export function AppearanceSwitch() {
  const enabled = useAmbience();
  return (
    <Button
      type="button"
      className="appearance-switch justify-between px-3 py-3 text-sm"
      aria-pressed={enabled}
      onClick={() => {
        fallback = !enabled;
        try {
          localStorage.setItem(AMBIENCE_STORAGE_KEY, enabled ? "off" : "on");
        } catch {
          /* Keep the control usable when storage is unavailable. */
        }
        window.dispatchEvent(new Event(CHANGE));
      }}
    >
      <span className="inline-flex items-center gap-2">
        <Sparkles className="size-4 text-accent" aria-hidden="true" />
        Interactive ambience
      </span>
      <span className={`text-xs ${enabled ? "text-up" : "text-down"}`}>{enabled ? "On" : "Off"}</span>
    </Button>
  );
}
