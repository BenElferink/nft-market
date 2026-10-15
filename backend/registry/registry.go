package registry

import _ "embed"

// Venues is the captured public Cardano watch-address registry.
//
//go:embed venues.json
var Venues []byte

// ApprovedReleases is generated from the versioned browser manifests. Null
// means no installed release; external JSON cannot replace the reviewed scripts.
//
//go:embed releases.json
var ApprovedReleases []byte
