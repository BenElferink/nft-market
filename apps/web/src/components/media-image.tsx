"use client";

import { useLayoutEffect, useRef, useState, type ComponentProps, type SyntheticEvent } from "react";
import { artPath, mediaSrc } from "@/lib/art";

export function imageLoadState(img: HTMLImageElement | null): "pending" | "ready" | "failed" {
  if (!img?.complete) return "pending";
  return img.naturalWidth > 0 ? "ready" : "failed";
}

// Shared visual only: rendering a skeleton never gates the media request.
export function MediaSkeleton({ className = "" }: { className?: string }) {
  return <span data-testid="media-skeleton" aria-hidden="true" className={`media-skeleton pointer-events-none absolute inset-0 z-[1] ${className}`} />;
}

type MediaImageProps = Omit<ComponentProps<"img">, "src" | "alt"> & {
  src: string;
  alt: string;
  priority?: boolean;
  /** Enable only outside a card link or gallery thumbnail button. */
  interactive?: boolean;
  compact?: boolean;
  fallbackSrc?: string;
  /** Explicit Open original target when it differs from the displayed source. */
  originalHref?: string;
};

export function MediaImage(props: MediaImageProps) {
  const [retry, setRetry] = useState(0);
  return <MediaImageSession key={JSON.stringify([props.src, retry])} {...props} onRetry={() => setRetry(value => value + 1)} />;
}

function MediaImageSession({ src: rawSrc, alt, priority = false, interactive = false, compact = false, fallbackSrc = artPath(rawSrc), originalHref, onRetry, onError, onLoad, ...rest }: MediaImageProps & { onRetry: () => void }) {
  const source = mediaSrc(rawSrc, rawSrc);
  const openHref = originalHref ?? source;
  const [failed, setFailed] = useState(false);
  const [pending, setPending] = useState(false);
  const imageRef = useRef<HTMLImageElement>(null);
  const alive = useRef(true);
  const settled = useRef(false);

  function fail(event?: SyntheticEvent<HTMLImageElement>) {
    if (!alive.current || settled.current) return;
    settled.current = true;
    setPending(false);
    setFailed(true);
    if (event) onError?.(event);
  }

  useLayoutEffect(() => {
    alive.current = true;
    // Recover an error fired before hydration. Slow images remain native pending
    // requests; scrolling and elapsed time never remove or replace their src.
    const state = imageLoadState(imageRef.current);
    if (state === "failed") fail();
    else if (state === "ready") settled.current = true;
    // Add the overlay only after checking the DOM: cached/server-rendered images
    // stay visible before hydration, including when JavaScript is disabled.
    else if (!settled.current) setPending(true);
    return () => { alive.current = false; };
    // This keyed session owns one source and one explicit retry.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  if (failed) return (
    <span role="status" aria-label={`${alt || "Media"} unavailable`} className="absolute inset-0 block overflow-hidden">
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img src={fallbackSrc} alt="" className={rest.className ?? "absolute inset-0 h-full w-full object-cover"} style={rest.style} loading="eager" decoding="async" onError={event => { event.currentTarget.style.visibility = "hidden"; }} />
      {interactive ? <span className={`absolute inset-x-0 bottom-0 flex flex-wrap items-center justify-center bg-black/75 text-center text-xs text-white ${compact ? "gap-1 p-1" : "gap-x-4 gap-y-2 p-2"}`}>
        <button type="button" className="underline" onClick={onRetry}>Retry media</button>
        <a href={openHref} target="_blank" rel="noopener noreferrer" className="underline">Open original</a>
      </span> : null}
    </span>
  );

  return (
    <>
      {/* Native src/loading lets the browser discover images from the initial HTML. */}
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img {...rest} ref={imageRef} src={source} alt={alt} loading={priority ? "eager" : rest.loading ?? "lazy"} fetchPriority={priority ? "high" : rest.fetchPriority} decoding={rest.decoding ?? "async"}
        onError={event => fail(event)}
        onLoad={event => {
          if (!alive.current || settled.current) return;
          settled.current = true;
          setPending(false);
          onLoad?.(event);
        }}
      />
      {pending ? <MediaSkeleton /> : null}
    </>
  );
}
