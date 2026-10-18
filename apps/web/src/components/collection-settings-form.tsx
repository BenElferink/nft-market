"use client";

import { Button } from "@/components/ui/button";
import Link from "next/link";
import { useEffect, useRef, useState } from "react";
import type { ChainId } from "@aggro/types";
import { DEFAULT_COLLECTION_TWITTER, xUsername } from "@aggro/types";
import { collectionSettingsMessage, collectionUploadMessage } from "@/lib/collection-messages";
import {
  collectionMediaForSave,
  sanitizeMultiline,
  sanitizeSocial,
  sanitizeText,
  sanitizeUrl,
  sanitizeXUsername,
} from "@/lib/sanitize";
import { publicAPI } from "@/lib/public-api";
import { OwnerGate } from "@/components/owner-gate";
import { Drawer } from "@/components/drawer";
import { useWalletSession } from "@/components/wallet-session";

type SettingsState = {
  revision?: number;
  title: string;
  description: string;
  ownerStakeKey: string;
  ownerAddress: string;
  royaltyBps: number;
  logo: string;
  banner: string;
  twitter?: string;
  discord?: string;
  website?: string;
};

export function CollectionSettingsButton({
  policyId,
  chain,
  initial,
}: {
  policyId: string;
  chain?: ChainId;
  initial: SettingsState;
}) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button
        type="button"
        data-testid="collection-settings-open"
        className="px-3 py-1.5 text-sm"
        onClick={() => setOpen(true)}
      >
        Settings
      </Button>
      <Drawer
        open={open}
        onClose={() => setOpen(false)}
        title="Collection settings"
        testId="collection-settings-drawer"
        wide
      >
        <CollectionSettingsForm
          key={`${chain ?? "cardano"}:${policyId}`}
          policyId={policyId}
          chain={chain}
          initial={{ ...initial, twitter: xUsername(initial.twitter) || DEFAULT_COLLECTION_TWITTER }}
        />
      </Drawer>
    </>
  );
}

export function CollectionSettingsForm(props: { policyId: string; chain?: ChainId; initial: SettingsState }) {
  return <CollectionSettingsBody key={`${props.chain ?? "cardano"}:${props.policyId}`} {...props} />;
}

function CollectionSettingsBody({
  policyId,
  chain,
  initial,
}: {
  policyId: string;
  chain?: ChainId;
  initial: SettingsState;
}) {
  const session = useWalletSession();
  const [state, setState] = useState(initial);
  const [saved, setSaved] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [uploading, setUploading] = useState<"logo" | "banner" | null>(null);

  const authorityKey = `${chain ?? "cardano"}:${policyId}`;
  const [verifiedAuthority, setVerifiedAuthority] = useState<string | null>(null);
  const authorityReady = verifiedAuthority === authorityKey;
  const signing = useRef(false);
  const authorityRequest = useRef<AbortController | null>(null);
  const [saving, setSaving] = useState(false);
  const [retry, setRetry] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    authorityRequest.current = controller;
    void publicAPI.collection({ path: { chain: chain ?? "cardano", policy: policyId }, query: { ownership: "live" }, signal: controller.signal })
      .then(row => {
        if (controller.signal.aborted) return;
        setState({ ...row, ownerStakeKey: row.ownerStakeKey ?? "", royaltyBps: row.royaltyBps ?? 0, ...row.socials });
        setVerifiedAuthority(authorityKey); setError(null);
      }).catch(error => {
        if (!controller.signal.aborted) setError(error instanceof Error ? error.message : "Current collection ownership could not be verified.");
      });
    return () => controller.abort();
  }, [chain, policyId, authorityKey, retry]);

  async function upload(kind: "logo" | "banner", file: File) {
    setError(null);
    setUploading(kind);
    try {
      const bytes = await file.arrayBuffer();
      const digest = await crypto.subtle.digest("SHA-256", bytes);
      const hash = [...new Uint8Array(digest)].map((byte) => byte.toString(16).padStart(2, "0")).join("");
      const timestamp = Date.now();
      const proof = await session.signPayload(collectionUploadMessage(chain ?? "cardano", policyId, kind, hash, timestamp));
      const body = new FormData();
      body.append("file", file);
      const json = await publicAPI.uploadMedia({ body, headers: {
        "X-Upload-Chain": chain ?? "cardano", "X-Upload-Policy": policyId, "X-Upload-Kind": kind,
        "X-Upload-Hash": hash, "X-Upload-Timestamp": String(timestamp), "X-Upload-Signature": proof.signature, "X-Upload-Key": proof.key,
      } });
      setState((cur) => ({ ...cur, [kind]: json.url! }));
    } catch (uploadError) {
      setError(uploadError instanceof Error ? uploadError.message : "Upload failed.");
    } finally {
      setUploading(null);
    }
  }

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!xUsername(state.twitter)) {
      setError("An X username is required so collectors can reach the owner.");
      return;
    }
    if (!authorityReady || signing.current || uploading !== null) return;
    const { ownerStakeKey, ownerAddress, royaltyBps } = state;
    const twitter = sanitizeXUsername(state.twitter);
    if (!twitter) {
      setError("An X username is required so collectors can reach the owner.");
      return;
    }
    const media = collectionMediaForSave(state.logo, state.banner, state);
    const discord = sanitizeSocial(state.discord) ?? "";
    const website = sanitizeUrl(state.website) ?? "";
    const timestamp = Date.now();
    const payload = {
      revision: state.revision ?? 0, timestamp,
      chain: chain ?? "cardano",
      policyId,
      title: sanitizeText(state.title, 120),
      description: sanitizeMultiline(state.description, 4000),
      ownerStakeKey,
      ownerAddress,
      royaltyBps,
      logo: media.logo,
      banner: media.banner,
      twitter,
      discord,
      website,
    };
    const message = collectionSettingsMessage(payload);
    signing.current = true;
    setSaving(true);
    try {
      const proof = await session.signPayload(message);
      if (authorityRequest.current?.signal.aborted) return;
      const row = await publicAPI.saveCollection({ signal: authorityRequest.current?.signal, path: { chain: chain ?? "cardano", policy: policyId }, body: {
        revision: payload.revision, timestamp, title: payload.title, description: payload.description,
        ownerStakeKey, ownerAddress, royaltyBps, logo: payload.logo, banner: payload.banner, twitter, discord, website, ...proof,
      } });
      setState(cur => ({ ...cur, revision: row.revision })); setSaved(true);
    } catch (saveError) { setError(saveError instanceof Error ? saveError.message : "Save failed."); }
    finally { signing.current = false; setSaving(false); }

  }

  if (!authorityReady) return <div className="space-y-3 p-3 sm:p-4" aria-busy={!error}>
    <p role={error ? "alert" : "status"} className="text-sm text-muted">{error ?? "Loading current collection ownership…"}</p>
    {error ? <Button className="px-3 py-2" type="button" onClick={() => { setError(null); setRetry(n => n + 1); }}>Try again</Button> : null}
  </div>;
  return (
    <OwnerGate ownerStakeKey={state.ownerStakeKey || state.ownerAddress} twitter={state.twitter}>
      <form data-testid="collection-settings" className="space-y-4" onSubmit={onSubmit}>
        <p className="rounded-xl border border-border bg-background p-3 text-sm leading-relaxed text-muted">Profile changes require an ownership signature; on-chain ownership and royalties are managed separately in the registry.</p>
        <Field label="Title" value={state.title} onChange={(title) => setState({ ...state, title })} />
        <label className="block text-sm">
          Description
          <textarea
            className="mt-1 w-full min-h-11 rounded-xl border border-border bg-background px-3 py-2"
            rows={3}
            value={state.description}
            maxLength={4000}
            onChange={(e) => setState({ ...state, description: e.target.value })}
          />
        </label>
        <Field
          label="Owner stake key"
          value={state.ownerStakeKey}
          readOnly
        />
        <Field
          label="Royalty payment address"
          value={state.ownerAddress}
          readOnly
        />
        <Field
          label="Royalty (bps)"
          value={state.royaltyBps ? String(state.royaltyBps) : ""}
          readOnly
        />
        <p className="text-xs text-muted">Ownership and royalties are read from the on-chain registry. <Link className="underline" href={`/operator/registry?policy=${policyId}`}>Update the registry with your wallet</Link>.</p>
        <MediaField label="Logo" kind="logo" busy={uploading === "logo"} onFile={(file) => void upload("logo", file)} />
        <MediaField
          label="Banner"
          kind="banner"
          busy={uploading === "banner"}
          onFile={(file) => void upload("banner", file)}
        />
        <label className="block text-sm">
          X username (required)
          <span className="mt-1 flex items-center min-h-11 rounded-xl border border-border bg-background">
            <span className="pl-3 text-muted" aria-hidden="true">
              @
            </span>
            <input
              aria-label="X username"
              className="min-h-11 min-w-0 flex-1 bg-transparent px-2 py-2 outline-none"
              value={xUsername(state.twitter) ?? state.twitter ?? ""}
              required
              maxLength={15}
              autoComplete="off"
              spellCheck={false}
              onChange={(e) => setState({ ...state, twitter: e.target.value.replace(/^@/, "") })}
            />
          </span>
        </label>
        <Field label="Discord" value={state.discord ?? ""} onChange={(discord) => setState({ ...state, discord })} />
        <Field label="Website" value={state.website ?? ""} onChange={(website) => setState({ ...state, website })} />
        {error ? <p role="alert" className="text-sm text-danger">{error}</p> : null}
        {saved ? <p role="status" className="text-sm text-up">Saved.</p> : null}
        <Button variant="primary" type="submit" disabled={saving || uploading !== null} className="px-4 py-2 text-sm">
          Save collection
        </Button>
      </form>
    </OwnerGate>
  );
}

function MediaField({
  label,
  kind,
  busy,
  onFile,
}: {
  label: string;
  kind: "logo" | "banner";
  busy: boolean;
  onFile: (file: File) => void;
}) {
  return (
    <label className="block text-sm">
      {label}
      <input
        className="mt-1 block min-h-11 w-full text-sm file:mr-3 file:min-h-11 file:rounded-xl file:border file:border-border file:bg-background file:px-3 file:text-foreground"
        type="file"
        accept="image/png,image/jpeg,image/webp,image/gif"
        disabled={busy}
        onChange={(e) => {
          const file = e.target.files?.[0];
          if (file) onFile(file);
        }}
      />
      <span className="mt-1 block text-xs text-muted">
        {kind === "banner" ? "Max 5 MB." : "Max 1.5 MB."}
        {busy ? " Uploading…" : ""}
      </span>
    </label>
  );
}

function Field({
  label,
  value,
  onChange,
  required,
  readOnly,
}: {
  label: string;
  value: string;
  onChange?: (v: string) => void;
  readOnly?: boolean;
  required?: boolean;
}) {
  return (
    <label className="block text-sm">
      {label}
      <input
        className="mt-1 w-full min-h-11 rounded-xl border border-border bg-background px-3 py-2"
        value={value}
        required={required}
        readOnly={readOnly}
        maxLength={200}
        onChange={onChange ? (e) => onChange(e.target.value) : undefined}
      />
    </label>
  );
}
