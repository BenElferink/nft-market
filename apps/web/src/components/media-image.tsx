"use client";

import {
  useLayoutEffect,
  useRef,
  useState,
  type ComponentProps,
} from "react";
import { mediaSrc, thumbnailSrc } from "@/lib/art";

export function imageLoadState(img: HTMLImageElement | null): "pending" | "ready" | "failed" {
  if (!img?.complete) return "pending";
  return img.naturalWidth > 0 ? "ready" : "failed";
}

export function MediaSkeleton({ className = "" }: { className?: string }) {
  return (
    <span
      data-testid="media-skeleton"
      aria-hidden="true"
      className={`media-skeleton pointer-events-none absolute inset-0 z-[1] ${className}`}
    />
  );
}

type MediaImageProps = Omit<ComponentProps<"img">, "src" | "alt"> & {
  src: string;
  alt: string;
  thumbnail?: boolean;
};

export function MediaImage({
  src: rawSrc,
  alt,
  className = "",
  thumbnail = false,
  onLoad,
  onError,
  ...rest
}: MediaImageProps) {
  const original = mediaSrc(rawSrc, rawSrc);
  const optimized = thumbnail ? thumbnailSrc(original) : original;
  const [input, setInput] = useState(optimized);
  const [fallback, setFallback] = useState(false);
  if (input !== optimized) { setInput(optimized); setFallback(false); }
  const src = fallback ? original : optimized;
  const imgRef = useRef<HTMLImageElement>(null);
  const [ready, setReady] = useState(false);
  const [failed, setFailed] = useState(false);
  const [loadedSrc, setLoadedSrc] = useState(src);
  if (src !== loadedSrc) {
    setLoadedSrc(src);
    setReady(false);
    setFailed(false);
  }

  useLayoutEffect(() => {
    const state = imageLoadState(imgRef.current);
    if (state === "ready") setReady(true);
    else if (state === "failed") {
      if (src !== original) setFallback(imgRef.current?.complete === true);
      else setFailed(true);
    }
  }, [src, original]);

  return (
    <>
      {failed ? null : (
        // Generated SVG, stored media, or CIP-30 wallet icons. Env is not required.
        // eslint-disable-next-line @next/next/no-img-element
        <img
          ref={imgRef}
          src={src}
          alt={alt}
          className={className}
          loading="lazy"
          decoding="async"
          onLoad={(event) => {
            setReady(true);
            onLoad?.(event);
          }}
          onError={(event) => {
            if (src !== original) { setFallback(true); return; }
            setFailed(true);
            onError?.(event);
          }}
          {...rest}
        />
      )}
      {ready || failed ? null : <MediaSkeleton />}
    </>
  );
}
