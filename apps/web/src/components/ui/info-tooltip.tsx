"use client";

import { useEffect, useId, useRef, useState, type ReactNode } from "react";
import { Info } from "lucide-react";
import { IconButton } from "./button";

/** Short, noninteractive help available on hover, keyboard focus, or tap. */
export function InfoTooltip({ label, children }: { label: string; children: ReactNode }) {
  const [open, setOpen] = useState(false);
  const id = useId();
  const ref = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    if (!open) return;
    const outside = (event: PointerEvent) => {
      if (event.target instanceof Node && !ref.current?.contains(event.target)) setOpen(false);
    };
    const escape = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      setOpen(false);
    };
    document.addEventListener("pointerdown", outside, true);
    // Window capture dismisses help before the containing dialog handles Escape.
    window.addEventListener("keydown", escape, true);
    return () => {
      document.removeEventListener("pointerdown", outside, true);
      window.removeEventListener("keydown", escape, true);
    };
  }, [open]);
  return (
    <span
      ref={ref}
      className="relative inline-flex shrink-0"
      onPointerEnter={event => { if (event.pointerType !== "touch") setOpen(true); }}
      onPointerLeave={() => { if (!ref.current?.contains(document.activeElement)) setOpen(false); }}
      onBlur={event => { if (!event.currentTarget.contains(event.relatedTarget)) setOpen(false); }}
    >
      <IconButton label={label} aria-describedby={open ? id : undefined} onFocus={() => setOpen(true)} onClick={() => setOpen(true)}>
        <Info className="size-4" aria-hidden="true" />
      </IconButton>
      {open ? <span id={id} role="tooltip" className="absolute right-0 top-full z-10 mt-2 w-60 rounded-[var(--radius-control)] border border-border bg-surface p-3 text-xs leading-relaxed text-foreground shadow-lg">{children}</span> : null}
    </span>
  );
}
