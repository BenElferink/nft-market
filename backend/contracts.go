package backend

import _ "embed"

// OpenAPI is the shared public contract used for response projection and client
// generation. Internal indexer fields never cross the public boundary.
//
//go:embed openapi.json
var OpenAPI []byte
