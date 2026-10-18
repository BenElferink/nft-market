"use client";

import { useTransition } from "react";
import { useRouter } from "next/navigation";
import { RefreshCw, TriangleAlert } from "lucide-react";
import { Button } from "./button";

/** Refreshes server-rendered data while keeping the failure and recovery explicit. */
export function UnavailableState({ title }: { title: string }) {
  const router = useRouter();
  const [pending, startTransition] = useTransition();
  return (
    <section
      role="alert"
      aria-busy={pending}
      className="surface-panel space-y-3 p-3 sm:p-4"
    >
      <TriangleAlert className="size-6 text-warning" aria-hidden="true" />
      <h1 className="text-xl font-semibold tracking-tight sm:text-2xl">{title}</h1>
      <p className="max-w-lg text-sm leading-relaxed text-muted">
        We couldn’t retrieve the latest market data. Your wallet and saved items
        are unchanged.
      </p>
      <Button
        variant="primary"
        className="px-4 py-2.5 text-sm"
        disabled={pending}
        onClick={() => startTransition(() => router.refresh())}
      >
        <RefreshCw className="size-4" aria-hidden="true" />
        {pending ? "Retrying…" : "Try again"}
      </Button>
    </section>
  );
}
