"use client";

import { IconButton } from "@/components/ui/button";
import { X } from "lucide-react";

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
      className={`toast-card glass pointer-events-auto flex max-w-md items-start gap-3 rounded-[20px] p-3 sm:p-4 text-sm ${
        toast.leaving ? "animate-toast-out" : "animate-toast-in"
      } ${ok ? "text-[var(--up)]" : "text-danger"}`}
      role={toast.tone === "error" ? "alert" : "status"}
    >
      <p className="min-w-0 flex-1">{toast.message}</p>
      <IconButton
        label="Dismiss"
        data-testid="toast-dismiss"
        className="opacity-70 hover:opacity-100"
        onClick={() => onDismiss(toast.id)}
      >
        <X className="h-3.5 w-3.5" aria-hidden="true" />
      </IconButton>
    </div>
  );
}
