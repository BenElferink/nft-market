"use client";

import { useEffect, useRef, useState } from "react";
import { ApiError, apiGet } from "@/lib/api";
import { POLL_MS, type PollSnapshot } from "@/lib/types";

export function emptyPoll<T>(): PollSnapshot<T> {
  return { status: "loading", data: null, error: null, updatedAt: null };
}

export function pollReady<T>(data: T, updatedAt: number): PollSnapshot<T> {
  return { status: "ready", data, error: null, updatedAt };
}

export function pollFailed<T>(previous: PollSnapshot<T>, message: string): PollSnapshot<T> {
  if (previous.data !== null) return { ...previous, status: "stale", error: message };
  return { status: "error", data: null, error: message, updatedAt: null };
}

function isAbort(error: unknown): boolean {
  return error instanceof Error && error.name === "AbortError";
}

function failureMessage(error: unknown): string {
  if (error instanceof ApiError && error.status !== 401) return error.message;
  return "Could not reach the console.";
}

export function usePolledGet<T>(
  enabled: boolean,
  path: string | null,
  parse: (value: unknown) => T,
  onUnauthorized: () => void,
): PollSnapshot<T> {
  const [snapshot, setSnapshot] = useState<PollSnapshot<T>>(emptyPoll);
  const requestKey = enabled && path != null ? path : null;
  const [trackedKey, setTrackedKey] = useState<string | null>(requestKey);
  if (trackedKey !== requestKey) {
    setTrackedKey(requestKey);
    setSnapshot(emptyPoll());
  }
  const onUnauthorizedRef = useRef(onUnauthorized);
  onUnauthorizedRef.current = onUnauthorized;
  const parseRef = useRef(parse);
  parseRef.current = parse;

  useEffect(() => {
    if (!enabled || path == null) return;
    let cancelled = false;
    let inFlight = false;
    let controller: AbortController | null = null;
    let generation = 0;

    const tick = async () => {
      if (inFlight) return;
      inFlight = true;
      const current = new AbortController();
      controller = current;
      const ticket = ++generation;
      let timedOut = false;
      const timeout = window.setTimeout(() => {
        timedOut = true;
        current.abort();
      }, 20_000);
      try {
        const data = await apiGet(path, parseRef.current, current.signal);
        if (cancelled || ticket !== generation) return;
        setSnapshot(pollReady(data, Date.now()));
      } catch (error) {
        if (cancelled || ticket !== generation) return;
        if (isAbort(error)) {
          if (timedOut) setSnapshot((previous) => pollFailed(previous, "The request timed out."));
          return;
        }
        if (error instanceof ApiError && error.status === 401) {
          onUnauthorizedRef.current();
          return;
        }
        setSnapshot((previous) => pollFailed(previous, failureMessage(error)));
      } finally {
        window.clearTimeout(timeout);
        if (ticket === generation) inFlight = false;
      }
    };

    void tick();
    const id = window.setInterval(() => void tick(), POLL_MS);
    return () => {
      cancelled = true;
      controller?.abort();
      window.clearInterval(id);
    };
  }, [enabled, path]);

  return snapshot;
}
