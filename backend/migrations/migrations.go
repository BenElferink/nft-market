package migrations

import "embed"

// Files includes transactional migrations and later concurrent indexes.
//
//go:embed *.sql concurrent/*.sql
var Files embed.FS
