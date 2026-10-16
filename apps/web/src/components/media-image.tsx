"use client";

import { useEffect, useLayoutEffect, useRef, useState, type ComponentProps, type SyntheticEvent } from "react";
import { parseIpfsReference, type MediaDelivery } from "@aggro/types";
import { artPath, mediaSrc } from "@/lib/art";
import { markMediaGatewayFailure, mediaGatewayCandidates, mediaRequestScheduler } from "@/lib/media-gateways";
import { useMediaGateways } from "@/components/media-context";

export function imageLoadState(img: HTMLImageElement | null): "pending" | "ready" | "failed" {
  if (!img?.complete) return "pending";
  return img.naturalWidth > 0 ? "ready" : "failed";
}

export function MediaSkeleton({ className = "" }: { className?: string }) {
  return <span data-testid="media-skeleton" aria-hidden="true" className={`media-skeleton pointer-events-none absolute inset-0 z-[1] ${className}`} />;
}

type MediaImageProps = Omit<ComponentProps<"img">, "src" | "alt"> & {
  src: string;
  alt: string;
  delivery?: MediaDelivery;
  priority?: boolean;
  detail?: boolean;
  /** Enable only outside a card link or gallery thumbnail button. */
  interactive?: boolean;
  compact?: boolean;
  /** Local stock artwork, rendered once after source recovery is exhausted. */
  fallbackSrc?: string;
};

export function MediaImage(props: MediaImageProps) {
  const gateways = useMediaGateways();
  // A keyed session gives each source its own events, deadlines and leases.
  // Gateway configuration does not change an optimized request already in flight.
  const key = JSON.stringify([props.src, props.delivery, props.priority, props.detail]);
  return <MediaImageSession key={key} {...props} gateways={gateways} />;
}

function MediaImageSession({ src: rawSrc, delivery, priority = false, detail = false, interactive = false, compact = false, fallbackSrc = artPath(rawSrc), alt, gateways, onError, ...rest }: MediaImageProps & { gateways: readonly string[] }) {
  const original = mediaSrc(rawSrc, rawSrc);
  const parsed = parseIpfsReference(rawSrc, gateways);
  const [identity, setIdentity] = useState(() => parsed ? `ipfs://${parsed.cid}${parsed.path}` : undefined);
  // Once recognized, content identity survives removal of its original gateway.
  if (!identity && parsed) setIdentity(`ipfs://${parsed.cid}${parsed.path}`);
  const routingSource = identity ?? rawSrc;
  const [requested, setRequested] = useState(!!priority);
  const gatewayKey = JSON.stringify(gateways);
  const [routing, setRouting] = useState(() => ({ key: gatewayKey, direct: mediaGatewayCandidates(routingSource, gateways, !priority) }));
  // Queued/offscreen images can adopt freshly loaded configuration. An active
  // image keeps its source so polling cannot restart a download or reset retries.
  if (!requested && routing.key !== gatewayKey) {
    setRouting({ key: gatewayKey, direct: mediaGatewayCandidates(routingSource, gateways, !priority) });
  }
  const direct = routing.direct;
  const managed = !!delivery || direct.length > 0;
  const optimized = delivery ? (detail ? delivery.large : delivery.small) : undefined;
  const attempts = optimized ? [optimized, direct[0] ?? original] : managed ? direct.slice(0, 2) : [original];
  const [attempt, setAttempt] = useState(0);
  const [retry, setRetry] = useState(0);
  const [fallback, setFallback] = useState<string>();
  const usedOrigins = useRef(new Set<string>());
  const exhausted = attempt >= attempts.length;
  const providers = new Set(attempts.map((url) => { try { return new URL(url).origin; } catch { return url; } })).size;
  function remainingCandidates() {
    const unused = (urls: string[]) => urls.filter(url => !usedOrigins.current.has(new URL(url, "https://aggro.pro").origin));
    const healthy = unused(mediaGatewayCandidates(routingSource, gateways));
    if (healthy.length) return healthy;
    const all = mediaGatewayCandidates(routingSource, gateways, false);
    return unused(all.length ? all : [original]);
  }

  if (exhausted) return (
    <span role="status" aria-label={`${alt || "Media"} unavailable`} className="absolute inset-0 block overflow-hidden">
      {/* Local artwork bypasses delivery retries and deadlines, including if it fails. */}
      {/* eslint-disable-next-line @next/next/no-img-element */}
      <img
        src={fallbackSrc}
        alt=""
        className={rest.className ?? "absolute inset-0 h-full w-full object-cover"}
        style={rest.style}
        loading="eager"
        decoding="async"
        onError={(event) => { event.currentTarget.style.visibility = "hidden"; }}
      />
      {interactive ? <span className={`absolute inset-x-0 bottom-0 flex flex-wrap items-center justify-center bg-black/75 text-center text-xs text-white ${compact ? "gap-1 p-1" : "gap-x-4 gap-y-2 p-2"}`}>
        <button type="button" className="underline" onClick={() => { usedOrigins.current.clear(); setFallback(undefined); setAttempt(0); setRetry((value) => value + 1); }}>Retry media</button>
        <a href={original} target="_blank" rel="noopener noreferrer" className="underline">Open original</a>
      </span> : null}
    </span>
  );

  return <MediaImageAttempt
    {...rest}
    key={`${attempt}:${retry}:${attempt === 1 && fallback ? fallback : attempts[attempt]}`}
    src={attempt === 1 && fallback ? fallback : attempts[attempt]}
    alt={alt}
    managed={managed}
    providers={providers}
    detail={detail}
    priority={priority && attempt === 0}
    delivery={optimized && attempt === 0 ? delivery : undefined}
    getCandidates={managed && !(optimized && attempt === 0) ? remainingCandidates : undefined}
    onStart={() => setRequested(true)}
    onFailure={(event, failedSource) => {
      if (managed) markMediaGatewayFailure(failedSource ?? attempts[attempt]);
      usedOrigins.current.add(new URL(failedSource ?? attempts[attempt], "https://aggro.pro").origin);
      const next = remainingCandidates()[0];
      if (next) setFallback(next);
      const nextAttempt = attempt + 1 < attempts.length && next ? attempt + 1 : attempts.length;
      setAttempt(nextAttempt);
      // Notify callers only after recovery is exhausted; stock-art failures never retry.
      if (event && nextAttempt >= attempts.length) onError?.(event);
    }}
  />;
}

type AttemptProps = Omit<MediaImageProps, "onError" | "interactive"> & {
  managed: boolean;
  providers: number;
  onFailure: (event?: SyntheticEvent<HTMLImageElement>, source?: string) => void;
  onStart: (source: string) => void;
  getCandidates?: () => string[];
};

function MediaImageAttempt({ src, alt, managed, providers, detail, priority, delivery, className = "", sizes, onLoad, onFailure, onStart, getCandidates, ...rest }: AttemptProps) {
  const imageRef = useRef<HTMLImageElement>(null);
  const alive = useRef(true);
  const settled = useRef(false);
  const releaseRef = useRef<(() => void) | null>(null);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const [eligible, setEligible] = useState(!!priority || !managed);
  const [started, setStarted] = useState(!!priority || !managed);
  const [ready, setReady] = useState(false);
  const [selectedSource, setSelectedSource] = useState(src);
  const sourceRef = useRef(src);
  const failureRef = useRef(onFailure);
  const candidatesRef = useRef(getCandidates);
  useLayoutEffect(() => { failureRef.current = onFailure; candidatesRef.current = getCandidates; });
  const activeSource = started && (eligible || ready) ? selectedSource : undefined;

  function release() {
    if (timerRef.current) clearTimeout(timerRef.current);
    timerRef.current = null;
    releaseRef.current?.();
    releaseRef.current = null;
  }

  function fail(event?: SyntheticEvent<HTMLImageElement>) {
    if (!alive.current || settled.current) return;
    settled.current = true;
    failureRef.current(event, sourceRef.current);
    release();
  }

  useEffect(() => {
    const image = imageRef.current;
    if (!managed || priority || !image) return;
    if (typeof IntersectionObserver === "undefined") {
      // Old browsers still load media; keep the update outside the effect setup.
      let cancelled = false;
      queueMicrotask(() => { if (!cancelled) setEligible(true); });
      return () => { cancelled = true; };
    }
    // Observe a stable box: the request element changes during gateway fallback.
    const observer = new IntersectionObserver(([entry]) => {
      if (!entry) return;
      setEligible(entry.isIntersecting);
      if (!entry.isIntersecting && !settled.current) setStarted(false);
    }, { rootMargin: "0px" });
    observer.observe(image.parentElement ?? image);
    return () => observer.disconnect();
  }, [managed, priority]);

  useEffect(() => {
    if (!managed || !eligible || settled.current) return;
    const begin = (done: () => void, source = src) => {
      if (!source) { done(); fail(); return; }
      sourceRef.current = source;
      setSelectedSource(source);
      onStart(source);
      releaseRef.current = done;
      setStarted(true);
      timerRef.current = setTimeout(() => fail(), detail ? 20_000 : 12_000);
    };
    if (priority) begin(mediaRequestScheduler.observe(src));
    else {
      const cancel = mediaRequestScheduler.schedule(src, providers, begin, getCandidates ? () => candidatesRef.current?.() ?? [] : undefined);
      if (!releaseRef.current) releaseRef.current = cancel;
    }
    return () => release();
    // This keyed attempt owns one source and callback throughout its lifetime.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [eligible, managed, priority, src, providers, detail]);

  useLayoutEffect(() => {
    alive.current = true;
    return () => { alive.current = false; release(); };
  }, []);

  useLayoutEffect(() => {
    if (!activeSource || settled.current) return;
    const state = imageLoadState(imageRef.current);
    if (state === "ready") {
      settled.current = true;
      release();
      setReady(true);
    } else if (state === "failed") fail();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [activeSource]);

  return <>
    {/* Delivery URLs bypass mediaSrc: normalization would discard gateway routing. */}
    {/* eslint-disable-next-line @next/next/no-img-element */}
    <img
      {...rest}
      ref={imageRef}
      src={activeSource}
      srcSet={activeSource && delivery ? `${delivery.small} 384w, ${delivery.large} 1024w` : undefined}
      sizes={delivery ? sizes ?? (detail ? "(min-width: 1024px) 50vw, 100vw" : "(min-width: 1024px) 25vw, (min-width: 640px) 33vw, 50vw") : sizes}
      alt={alt}
      className={className}
      style={{ ...rest.style, ...(!activeSource ? { opacity: 0 } : {}) }}
      loading={priority ? "eager" : rest.loading ?? "lazy"}
      fetchPriority={priority ? "high" : rest.fetchPriority}
      decoding="async"
      onLoad={(event) => {
        if (!alive.current || settled.current || !activeSource) return;
        settled.current = true;
        release();
        setReady(true);
        onLoad?.(event);
      }}
      onError={(event) => { if (activeSource) fail(event); }}
    />
    {ready ? null : <MediaSkeleton />}
  </>;
}
