"use client";

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

export type ToastTone = "error" | "ok";

type Toast = {
  id: number;
  message: string;
  tone: ToastTone;
  leaving?: boolean;
};

type ToastApi = {
  push: (message: string, tone?: ToastTone) => void;
  error: (message: string) => void;
  ok: (message: string) => void;
};

const ToastContext = createContext<ToastApi | null>(null);
const OUT_MS = 280;
const HOLD_MS = 7000;

let nextId = 1;

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([]);
  const timers = useRef(new Map<number, number>());
  const dismiss = useCallback((id: number) => {
    const existing = timers.current.get(id);
    if (existing) window.clearTimeout(existing);
    setToasts((cur) => cur.map((toast) => (toast.id === id ? { ...toast, leaving: true } : toast)));
    const timer = window.setTimeout(() => {
      timers.current.delete(id);
      setToasts((cur) => cur.filter((toast) => toast.id !== id));
    }, OUT_MS);
    timers.current.set(id, timer);
  }, []);
  const push = useCallback((message: string, tone: ToastTone = "error") => {
    const id = nextId++;
    setToasts((cur) => [...cur, { id, message, tone }]);
  }, []);
  const api = useMemo<ToastApi>(
    () => ({
      push,
      error: (message) => push(message, "error"),
      ok: (message) => push(message, "ok"),
    }),
    [push],
  );

  return (
    <ToastContext.Provider value={api}>
      {children}
      <ToastHost toasts={toasts} onDismiss={dismiss} />
    </ToastContext.Provider>
  );
}

export function useToast(): ToastApi {
  return useContext(ToastContext) ?? { push: () => {}, error: () => {}, ok: () => {} };
}

function ToastHost({ toasts, onDismiss }: { toasts: Toast[]; onDismiss: (id: number) => void }) {
  if (toasts.length === 0) return null;
  return (
    <div className="pointer-events-none fixed top-20 right-4 z-[95] flex w-max max-w-[min(24rem,calc(100vw-2rem))] flex-col-reverse items-stretch gap-2">
      {toasts.map((toast) => (
        <ToastCard key={toast.id} toast={toast} onDismiss={onDismiss} />
      ))}
    </div>
  );
}

function ToastCard({ toast, onDismiss }: { toast: Toast; onDismiss: (id: number) => void }) {
  useEffect(() => {
    if (toast.leaving) return;
    const timer = window.setTimeout(() => onDismiss(toast.id), HOLD_MS);
    return () => window.clearTimeout(timer);
  }, [toast.id, toast.leaving, onDismiss]);
  const ok = toast.tone === "ok";
  return (
    <div
      data-testid="toast"
      data-tone={toast.tone}
      data-leaving={toast.leaving ? "true" : undefined}
      className={`toast-card pointer-events-auto flex max-w-md items-start gap-3 rounded-2xl px-4 py-3 text-sm ${
        toast.leaving ? "animate-toast-out" : "animate-toast-in"
      } ${ok ? "text-[var(--up)]" : "text-danger"}`}
      role={toast.tone === "error" ? "alert" : "status"}
    >
      <p className="min-w-0 flex-1">{toast.message}</p>
      <button
        type="button"
        data-testid="toast-dismiss"
        className="shrink-0 rounded-full p-0.5 opacity-70 hover:opacity-100"
        aria-label="Dismiss"
        onClick={() => onDismiss(toast.id)}
      >
        <svg viewBox="0 0 16 16" className="h-3.5 w-3.5" aria-hidden="true">
          <path
            fill="currentColor"
            d="M3.2 3.2a.75.75 0 0 1 1.06 0L8 6.94l3.74-3.74a.75.75 0 1 1 1.06 1.06L9.06 8l3.74 3.74a.75.75 0 1 1-1.06 1.06L8 9.06l-3.74 3.74a.75.75 0 1 1-1.06-1.06L6.94 8 3.2 4.26a.75.75 0 0 1 0-1.06z"
          />
        </svg>
      </button>
    </div>
  );
}
