"use client";

import { useState } from "react";
import type { ChainId } from "@aggro/types";
import { DEFAULT_COLLECTION_TWITTER, SERVICE_STAKE_KEY, collectionApiPath, xUsername } from "@aggro/types";
import { collectionSettingsMessage } from "@/lib/cip30-sign";
import {
  collectionMediaForSave,
  sanitizeAddress,
  sanitizeBps,
  sanitizeMultiline,
  sanitizeSocial,
  sanitizeText,
  sanitizeUrl,
  sanitizeXUsername,
} from "@/lib/sanitize";
import { OwnerGate } from "@/components/owner-gate";
import { Drawer } from "@/components/drawer";
import { useWalletSession } from "@/components/wallet-session";

type SettingsState = {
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
      <button
        type="button"
        data-testid="collection-settings-open"
        className="btn-ghost px-3 py-1.5 text-sm"
        onClick={() => setOpen(true)}
      >
        Settings
      </button>
      <Drawer
        open={open}
        onClose={() => setOpen(false)}
        title="Collection settings"
        kicker="Owner"
        testId="collection-settings-drawer"
        wide
      >
        <CollectionSettingsForm
          policyId={policyId}
          chain={chain}
          initial={{ ...initial, twitter: xUsername(initial.twitter) || DEFAULT_COLLECTION_TWITTER }}
        />
      </Drawer>
    </>
  );
}

export function CollectionSettingsForm({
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

  async function upload(kind: "logo" | "banner", file: File) {
    setError(null);
    setUploading(kind);
    const body = new FormData();
    body.append("file", file);
    body.append("kind", kind);
    const res = await fetch("/api/media/upload", { method: "POST", body });
    setUploading(null);
    if (!res.ok) {
      setError((await res.json()).error ?? "Upload failed");
      return;
    }
    const json = (await res.json()) as { url?: string };
    if (!json.url) {
      setError("Upload failed");
      return;
    }
    setState((cur) => ({ ...cur, [kind]: json.url as string }));
  }

  async function onSubmit(e: React.FormEvent) {
    e.preventDefault();
    setError(null);
    if (!xUsername(state.twitter)) {
      setError("An X username is required so collectors can reach the owner.");
      return;
    }
    const royaltyBps = sanitizeBps(state.royaltyBps);
    if (royaltyBps == null) {
      setError("Royalty must be 0–10000");
      return;
    }
    const ownerStakeKey = sanitizeAddress(state.ownerStakeKey);
    const ownerAddress = sanitizeAddress(state.ownerAddress);
    const twitter = sanitizeXUsername(state.twitter);
    if (!twitter) {
      setError("An X username is required so collectors can reach the owner.");
      return;
    }
    const media = collectionMediaForSave(state.logo, state.banner, initial);
    const discord = sanitizeSocial(state.discord) ?? "";
    const website = sanitizeUrl(state.website) ?? "";
    const message = collectionSettingsMessage({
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
    });
    let proof: { signature: string; key: string };
    try {
      proof = await session.signPayload(message);
    } catch (signError) {
      setError(signError instanceof Error ? signError.message : "Wallet signature rejected.");
      return;
    }
    const res = await fetch(collectionApiPath(policyId, chain), {
      method: "PUT",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({
        ...state,
        twitter,
        signature: proof.signature,
        key: proof.key,
      }),
    });
    if (!res.ok) {
      setError((await res.json()).error ?? "Save failed");
      return;
    }
    setSaved(true);
  }

  return (
    <OwnerGate ownerStakeKey={state.ownerStakeKey || SERVICE_STAKE_KEY} twitter={state.twitter}>
      <form data-testid="collection-settings" className="space-y-4" onSubmit={onSubmit}>
        <Field label="Title" value={state.title} onChange={(title) => setState({ ...state, title })} />
        <label className="block text-sm">
          Description
          <textarea
            className="mt-1 w-full rounded-2xl border border-border bg-background/50 px-3 py-2"
            rows={3}
            value={state.description}
            maxLength={4000}
            onChange={(e) => setState({ ...state, description: e.target.value })}
          />
        </label>
        <Field
          label="Owner stake key"
          value={state.ownerStakeKey}
          onChange={(ownerStakeKey) => setState({ ...state, ownerStakeKey })}
        />
        <Field
          label="Royalty payment address"
          value={state.ownerAddress}
          onChange={(ownerAddress) => setState({ ...state, ownerAddress })}
        />
        <Field
          label="Royalty (bps)"
          value={state.royaltyBps ? String(state.royaltyBps) : ""}
          onChange={(v) => setState({ ...state, royaltyBps: v.trim() === "" ? 0 : Number(v) || 0 })}
        />
        <MediaField label="Logo" kind="logo" busy={uploading === "logo"} onFile={(file) => void upload("logo", file)} />
        <MediaField
          label="Banner"
          kind="banner"
          busy={uploading === "banner"}
          onFile={(file) => void upload("banner", file)}
        />
        <label className="block text-sm">
          X username (required)
          <span className="mt-1 flex items-center rounded-2xl border border-border bg-background/50">
            <span className="pl-3 text-muted" aria-hidden="true">
              @
            </span>
            <input
              aria-label="X username"
              className="min-w-0 flex-1 bg-transparent px-2 py-2 outline-none"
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
        {error ? <p className="text-sm text-danger">{error}</p> : null}
        {saved ? <p className="text-sm text-up">Saved.</p> : null}
        <button type="submit" className="btn-primary px-4 py-2 text-sm">
          Save collection
        </button>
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
        className="mt-1 block w-full text-sm"
        type="file"
        accept="image/png,image/jpeg,image/webp,image/gif,image/svg+xml"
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
}: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  required?: boolean;
}) {
  return (
    <label className="block text-sm">
      {label}
      <input
        className="mt-1 w-full rounded-2xl border border-border bg-background/50 px-3 py-2"
        value={value}
        required={required}
        maxLength={200}
        onChange={(e) => onChange(e.target.value)}
      />
    </label>
  );
}
