package registry

import _ "embed"

// Venues is the captured public Cardano watch-address registry.
//
//go:embed venues.json
var Venues []byte

// GatedVenues are watch addresses whose retained history is filled by the
// bounded venue backfill (#338). They join the watch set, and its fingerprint,
// in ordered stages: stage N joins only once the history cursor has moved to
// the fingerprint of the base set plus stages 1..N, in an activation commit.
// Until then the primary walk is unaffected. Never move an address to another
// stage or edit an activated stage: that changes an installed fingerprint.
//
//go:embed venues-gated.json
var GatedVenues []byte

// ApprovedReleases is generated from the versioned browser manifests. Null
// means no installed release; external JSON cannot replace the reviewed scripts.
//
//go:embed releases.json
var ApprovedReleases []byte
