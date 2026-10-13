package registry

import _ "embed"

// Venues is the captured public Cardano watch-address registry.
//
//go:embed venues.json
var Venues []byte
