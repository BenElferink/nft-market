package registry

import _ "embed"

// Venues is the captured public Cardano watch-address registry.
//
//go:embed venues.json
var Venues []byte

// GatedVenues are watch addresses whose retained history is filled by the
// bounded venue backfill (#338). They join the watch set, and its fingerprint,
// only once the history cursor has moved to the extended fingerprint in the
// backfill's final commit. Until then the primary walk is unaffected.
//
//go:embed venues-gated.json
var GatedVenues []byte

// ApprovedReleases is generated from the versioned browser manifests. Null
// means no installed release; external JSON cannot replace the reviewed scripts.
//
//go:embed releases.json
var ApprovedReleases []byte
