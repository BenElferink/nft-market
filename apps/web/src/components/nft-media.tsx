"use client";

import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import type { MediaDelivery } from "@aggro/types";
import type { ArtKind } from "@/lib/art";
import { artPath, mediaSrc } from "@/lib/art";
import { MediaImage, MediaSkeleton } from "@/components/media-image";
import { classifyMedia, mediaKindLabel, type MediaKind } from "@/lib/media-kind";

export function MediaWell({
  aspect = "aspect-square",
  className = "",
  children,
}: {
  aspect?: string;
  className?: string;
  children: ReactNode;
}) {
  return (
    <div className={`media-zoom relative block w-full overflow-hidden bg-background ${aspect} ${className}`}>
      {children}
    </div>
  );
}

function KindBadge({ kind }: { kind: MediaKind }) {
  return (
    <span className="badge rounded-full border border-white/20 bg-black/40 px-2.5 text-[11px] uppercase tracking-[0.14em] text-white backdrop-blur">
      {mediaKindLabel(kind)}
    </span>
  );
}

function Poster({ src, className = "" }: { src: string; className?: string }) {
  return (
    <MediaImage src={src} alt="" fallbackSrc={src} className={`absolute inset-0 h-full w-full object-cover ${className}`} />
  );
}

function videoLoadState(video: HTMLVideoElement | null): boolean {
  return !!video && video.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA;
}

function PendingVideo({
  src,
  name,
  className,
  fill,
  controls,
  poster,
}: {
  src: string;
  name: string;
  className: string;
  fill: string;
  controls: boolean;
  poster: string;
}) {
  const videoRef = useRef<HTMLVideoElement>(null);
  const [ready, setReady] = useState(false);
  const [loadedSrc, setLoadedSrc] = useState(src);
  if (src !== loadedSrc) {
    setLoadedSrc(src);
    setReady(false);
  }

  useLayoutEffect(() => {
    if (videoLoadState(videoRef.current)) setReady(true);
  }, [src]);

  return (
    <>
      <video
        ref={videoRef}
        src={src}
        aria-label={name}
        className={`${fill} bg-background ${className}`}
        muted={!controls}
        loop
        autoPlay={!controls}
        playsInline
        controls={controls}
        poster={poster}
        preload="metadata"
        onLoadedData={() => setReady(true)}
        onError={() => setReady(true)}
      />
      {ready ? null : <MediaSkeleton />}
    </>
  );
}

function iframeLoadState(frame: HTMLIFrameElement | null): boolean {
  if (!frame) return false;
  try {
    return frame.contentDocument?.readyState === "complete";
  } catch {
    return false;
  }
}

function PendingIframe({ src, name, className }: { src: string; name: string; className: string }) {
  const frameRef = useRef<HTMLIFrameElement>(null);
  const [ready, setReady] = useState(false);
  const [loadedSrc, setLoadedSrc] = useState(src);
  if (src !== loadedSrc) {
    setLoadedSrc(src);
    setReady(false);
  }

  useLayoutEffect(() => {
    if (iframeLoadState(frameRef.current)) setReady(true);
  }, [src]);

  return (
    <>
      <iframe
        ref={frameRef}
        src={src}
        title={name}
        sandbox="allow-scripts"
        referrerPolicy="no-referrer"
        className={`absolute inset-0 h-full w-full border-0 bg-background ${className}`}
        onLoad={() => setReady(true)}
        onError={() => setReady(true)}
      />
      {ready ? null : <MediaSkeleton />}
    </>
  );
}

export function NftMedia({
  seed,
  name,
  image,
  mime,
  kind = "token",
  className = "",
  fit = "cover",
  controls = false,
  variant = "thumb",
  delivery,
  sizes,
  priority = false,
  compact = kind === "logo",
}: {
  seed: string;
  name: string;
  image?: string;
  mime?: string;
  kind?: ArtKind;
  className?: string;
  fit?: "cover" | "contain";
  controls?: boolean;
  variant?: "full" | "thumb";
  delivery?: MediaDelivery;
  sizes?: string;
  priority?: boolean;
  compact?: boolean;
}) {
  const poster = artPath(seed, kind);
  const src = mediaSrc(image, seed, kind);
  const mediaKind = classifyMedia(image || src, mime);
  const object = fit === "contain" ? "object-contain" : "object-cover";
  const fill = `absolute inset-0 h-full w-full ${object}`;

  if (variant === "thumb" && !controls && mediaKind !== "image") {
    return (
      <div className={`absolute inset-0 ${className}`}>
        <Poster src={poster} />
        <div className="absolute inset-0 z-[2] flex items-end bg-gradient-to-t from-black/70 to-transparent p-1.5">
          <KindBadge kind={mediaKind} />
        </div>
      </div>
    );
  }

  if (mediaKind === "video") {
    return (
      <PendingVideo
        src={src}
        name={name}
        className={className}
        fill={fill}
        controls={controls}
        poster={poster}
      />
    );
  }

  if (mediaKind === "audio") {
    return (
      <div className={`absolute inset-0 ${className}`}>
        <Poster src={poster} />
        <div className="absolute inset-0 z-[2] bg-black/45" />
        <div className="absolute inset-x-3 bottom-3 z-[2]">
          <p className="mb-2 text-[11px] uppercase tracking-[0.16em] text-white/80">Audio</p>
          {controls ? <audio src={src} controls preload="metadata" className="w-full" aria-label={name} /> : <KindBadge kind="audio" />}
        </div>
      </div>
    );
  }

  if (mediaKind === "html") {
    if (controls) {
      return <PendingIframe src={src} name={name} className={className} />;
    }
    return (
      <div className={`absolute inset-0 ${className}`}>
        <Poster src={poster} />
        <div className="absolute inset-0 z-[2] flex items-end bg-gradient-to-t from-black/70 to-transparent p-3">
          <KindBadge kind="html" />
        </div>
      </div>
    );
  }

  if (mediaKind === "model" || mediaKind === "unknown") {
    return (
      <div className={`absolute inset-0 ${className}`}>
        <Poster src={poster} />
        <div className="absolute inset-0 z-[2] flex items-end bg-gradient-to-t from-black/70 to-transparent p-3">
          {controls && mediaKind === "unknown" ? (
            <a
              href={src}
              className="badge rounded-full border border-white/20 bg-black/40 px-2.5 text-[11px] uppercase tracking-[0.14em] text-white backdrop-blur"
            >
              Open file
            </a>
          ) : (
            <KindBadge kind={mediaKind} />
          )}
        </div>
      </div>
    );
  }

  return <MediaImage src={image || src} fallbackSrc={poster} alt={name} delivery={delivery} sizes={sizes} priority={priority} detail={controls} interactive={controls} compact={compact} className={`block bg-background ${fill} ${className}`} />;
}

export { mediaSrc, artPath };
export type { MediaKind };
