"use client";

import { useEffect, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { useClientReady } from "@/lib/use-client-ready";

export function Drawer({
  open,
  onClose,
  title,
  kicker,
  children,
  toolbar,
  footer,
  testId,
  wide = false,
  elevated = false,
  fill = false,
}: {
  open: boolean;
  onClose: () => void;
  title: string;
  kicker?: string;
  children: ReactNode;
  toolbar?: ReactNode;
  footer?: ReactNode;
  testId?: string;
  wide?: boolean;
  elevated?: boolean;
  fill?: boolean;
}) {
  const mounted = useClientReady();
  useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [open, onClose]);

  if (!mounted || !open) return null;

  return createPortal(
    <>
      <button
        type="button"
        className={`drawer-scrim fixed inset-0 ${elevated ? "z-[88]" : "z-[85]"} bg-black/45 backdrop-blur-sm`}
        aria-label="Close drawer"
        onClick={onClose}
      />
      <aside
        role="dialog"
        aria-modal="true"
        aria-labelledby="drawer-title"
        data-testid={testId}
        className={`drawer-panel fixed inset-y-0 right-0 ${elevated ? "z-[92]" : "z-[90]"} flex ${wide ? "w-[min(100%,42rem)]" : "w-[min(100%,28rem)]"} flex-col border-l border-border shadow-[0_0_80px_-24px_rgba(0,0,0,0.55)]`}
      >
        <div
          data-testid="drawer-header"
          className="drawer-header flex shrink-0 items-start justify-between gap-3 border-b border-border px-5 py-4 backdrop-blur-[28px]"
        >
          <div>
            {kicker ? <p className="text-[11px] uppercase tracking-[0.18em] text-muted">{kicker}</p> : null}
            <h2 id="drawer-title" className="text-xl font-semibold tracking-tight">
              {title}
            </h2>
          </div>
          <button type="button" className="btn-ghost px-2.5 py-1 text-sm" onClick={onClose}>
            Close
          </button>
        </div>
        <div className="drawer-body flex min-h-0 flex-1 flex-col overflow-hidden backdrop-blur-[28px]">
          {toolbar ? <div className="border-b border-border px-3 py-2">{toolbar}</div> : null}
          <div
            className={
              fill
                ? "flex min-h-0 flex-1 flex-col overflow-hidden p-4"
                : "flex-1 overflow-y-auto p-4"
            }
          >
            {children}
          </div>
          {footer ? <div className="border-t border-border p-4">{footer}</div> : null}
        </div>
      </aside>
    </>,
    document.body,
  );
}
