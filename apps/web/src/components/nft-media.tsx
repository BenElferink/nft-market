"use client";

import { AudioLines, Box, File, FileCode, ImageIcon, Video, ExternalLink } from "lucide-react";
import { Badge, badgeClassName, badgeIconClass } from "@/components/badge";
import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import type { ArtKind } from "@/lib/art";
import { artPath, mediaSrc } from "@/lib/art";
import { MediaImage, MediaSkeleton } from "@/components/media-image";
import { apiFileUrl, apiMediaCardSources, apiMediaUrl, isAssetUnit } from "@/lib/api-media";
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
  const Icon = { image: ImageIcon, video: Video, audio: AudioLines, model: Box, html: FileCode, unknown: File }[kind];
  return <Badge size="s" className="media-kind-badge" icon={<Icon className={badgeIconClass("s")} />}>{mediaKindLabel(kind)}</Badge>;
}

function Poster({ src, className = "" }: { src: string; className?: string }) {
  return (
    <MediaImage src={src} alt="" fallbackSrc={src} className={`absolute inset-0 h-full w-full object-cover ${className}`} />
  );
}

type PlaybackProps = {
  src: string;
  name: string;
  className: string;
  fill: string;
  controls: boolean;
  poster: string;
  mediaKind: "audio" | "video";
};

function NativeMediaAttempt({ src, name, className, fill, controls, poster, mediaKind, onFailure }: PlaybackProps & { onFailure: () => void }) {
  const mediaRef = useRef<HTMLVideoElement & HTMLAudioElement>(null);
  const [ready, setReady] = useState(false);
  const alive = useRef(true);
  const failed = useRef(false);

  function fail() {
    if (!alive.current || failed.current) return;
    failed.current = true;
    onFailure();
  }

  useLayoutEffect(() => {
    alive.current = true;
    const media = mediaRef.current;
    if (media?.error) fail();
    else if (media && media.readyState >= HTMLMediaElement.HAVE_CURRENT_DATA) setReady(true);
    return () => { alive.current = false; };
    // A keyed attempt owns exactly one native request.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const shared = {
    ref: mediaRef,
    src,
    "aria-label": name,
    controls,
    preload: "metadata" as const,
    onLoadedData: () => { if (alive.current && !failed.current) setReady(true); },
    onError: fail,
  };
  return (
    <>
      {mediaKind === "video" ? <video {...shared} className={`${fill} bg-background ${className}`} muted={!controls} loop autoPlay={!controls} playsInline poster={poster} /> : <audio {...shared} className="w-full" />}
      {ready ? null : <MediaSkeleton />}
    </>
  );
}

function PlaybackSession(props: PlaybackProps & { onRetry: () => void }) {
  const [failed, setFailed] = useState(false);
  if (failed) return (
    <div role="status" aria-label={`${props.name} unavailable`} className={`${props.mediaKind === "audio" ? "relative min-h-14" : "absolute inset-0"} z-[3] flex flex-wrap items-center justify-center gap-2 bg-black/75 p-2 text-xs text-white`}>
      <span>Media unavailable</span>
      {props.controls ? <button type="button" onClick={props.onRetry} className="underline">Retry media</button> : null}
    </div>
  );
  return <NativeMediaAttempt {...props} onFailure={() => setFailed(true)} />;
}

function PendingPlayback(props: PlaybackProps) {
  const [retry, setRetry] = useState(0);
  return <PlaybackSession key={JSON.stringify([props.src, props.mediaKind, retry])} {...props} onRetry={() => setRetry(value => value + 1)} />;
}

/** Shown when a file has no API files-route reference: there is no other source to try. */
function MediaUnavailable({ name, mediaKind }: { name: string; mediaKind: "audio" | "video" }) {
  return (
    <div role="status" aria-label={`${name} unavailable`} className={`${mediaKind === "audio" ? "relative min-h-14" : "absolute inset-0"} z-[3] flex items-center justify-center bg-black/75 p-2 text-xs text-white`}>
      <span>Media unavailable</span>
    </div>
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
  const alive = useRef(true);

  useLayoutEffect(() => {
    alive.current = true;
    if (iframeLoadState(frameRef.current)) setReady(true);
    return () => { alive.current = false; };
  }, []);

  return (
    <>
      <iframe ref={frameRef} src={src} title={name} sandbox="allow-scripts" referrerPolicy="no-referrer"
        className={`absolute inset-0 h-full w-full border-0 bg-background ${className}`}
        onLoad={() => { if (alive.current) setReady(true); }}
        onError={() => { if (alive.current) setReady(true); }} />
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
  sizes,
  priority = false,
  compact = kind === "logo",
  unit,
  file,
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
  sizes?: string;
  priority?: boolean;
  compact?: boolean;
  /** Catalogue unit; image kinds then load through the API asset route. */
  unit?: string;
  /**
   * The file's position in the catalogue's files list. Audio, video, extra image
   * files and "Open file" links load through the API files route; HTML loads the
   * route's directory form so relative assets resolve. Without it those kinds
   * show the poster, and audio and video report "Media unavailable".
   */
  file?: { unit: string; index: number };
}) {
  const poster = artPath(seed, kind);
  const src = mediaSrc(image, seed, kind);
  const mediaKind = classifyMedia(image || src, mime);
  const viaApi = file && isAssetUnit(file.unit) && Number.isInteger(file.index) && file.index >= 0 && file.index <= 255 ? file : undefined;
  const playableSrc = viaApi ? apiFileUrl(viaApi.unit, viaApi.index) : undefined;
  // HTML uses the directory form (`files/{k}/`) so the document's relative links
  // resolve under the same signed prefix; without a file ref it is not loaded.
  const documentSrc = viaApi ? apiFileUrl(viaApi.unit, viaApi.index, true) : undefined;
  const object = fit === "contain" ? "object-contain" : "object-cover";
  const fill = `absolute inset-0 h-full w-full ${object}`;

  if (variant === "thumb" && !controls && mediaKind !== "image") {
    return (
      <div className={`media-type-preview absolute inset-0 ${className}`}>
        <Poster src={poster} />
        <div className="media-type-preview-overlay absolute inset-0 z-[2] flex items-end bg-gradient-to-t from-black/70 to-transparent">
          <KindBadge kind={mediaKind} />
        </div>
      </div>
    );
  }

  if (mediaKind === "video") {
    if (!playableSrc) return (
      <div className={`absolute inset-0 ${className}`}>
        <Poster src={poster} />
        <MediaUnavailable name={name} mediaKind="video" />
      </div>
    );
    return (
      <PendingPlayback
        key={JSON.stringify([image || src, mediaKind])}
        mediaKind="video"
        src={playableSrc}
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
          {controls ? (playableSrc ? <PendingPlayback key={JSON.stringify([image || src, mediaKind])} src={playableSrc} name={name} className={className} fill={fill} controls={controls} poster={poster} mediaKind="audio" /> : <MediaUnavailable name={name} mediaKind="audio" />) : <KindBadge kind="audio" />}
        </div>
      </div>
    );
  }

  if (mediaKind === "html") {
    if (controls && documentSrc) {
      return <PendingIframe key={documentSrc} src={documentSrc} name={name} className={className} />;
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
          {controls ? (
            <div className="badge-row gap-2">
              {mediaKind === "model" ? <KindBadge kind="model" /> : null}
              {playableSrc ? <a href={playableSrc} className={badgeClassName({ size: "s", className: "badge-link" })}><ExternalLink className={badgeIconClass("s")} aria-hidden="true" />Open file</a> : null}
            </div>
          ) : (
            <KindBadge kind={mediaKind} />
          )}
        </div>
      </div>
    );
  }

  // An extra image file with no catalogue image unit loads through the API files route.
  if (!unit && playableSrc && kind === "token" && !/^data:/i.test(image ?? "")) {
    return <MediaImage src={playableSrc} originalHref={playableSrc} fallbackSrc={poster} alt={name} sizes={sizes} priority={priority} decoding="async" interactive={controls} compact={compact} className={`block bg-background ${fill} ${className}`} />;
  }

  // Collection art, owner uploads, data URIs and unit-less media keep the legacy path.
  const legacy = !image || kind !== "token" || /^data:/i.test(image) || image.startsWith("/");
  if (!legacy && isAssetUnit(unit)) {
    const cardSources = controls ? undefined : apiMediaCardSources(unit);
    const assetSrc = controls ? apiMediaUrl(unit, "large") : cardSources!.src;
    return <MediaImage src={assetSrc} srcSet={cardSources?.srcSet} originalHref={apiMediaUrl(unit, "original")} fallbackSrc={poster} alt={name} sizes={sizes} priority={priority} decoding="async" interactive={controls} compact={compact} className={`block bg-background ${fill} ${className}`} />;
  }

  return <MediaImage src={src} fallbackSrc={poster} alt={name} sizes={sizes} priority={priority} decoding={kind === "banner" && priority ? "auto" : "async"} interactive={controls} compact={compact} className={`block bg-background ${fill} ${className}`} />;
}

export { mediaSrc, artPath };
export type { MediaKind };
