package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// AssetImage is the catalogue's verdict for the image proxy.
type AssetImage struct {
	Listed bool // catalogued with a non-empty image
	GIF    bool // declared or named as an animated GIF
	// FileIndex maps a catalogue files[k] to nftcdn's metadata files index, or
	// -1 when it has none. Set only by the files route's lookup.
	FileIndex []int16
}

// AssetFilesRaw is the catalogue's display files list and raw metadata files
// array for one asset; the API derives the files[k] to nftcdn index mapping.
type AssetFilesRaw struct {
	Listed   bool
	Files    []byte // body->'files'
	Metadata []byte // {"files": body->'metadata'->'files'}
}

// AssetFilesGate reads one primary-key row for the files route. It returns no
// file location beyond what the catalogue already holds.
func (db *DB) AssetFilesGate(ctx context.Context, unit string) (AssetFilesRaw, error) {
	var out AssetFilesRaw
	err := db.Pool.QueryRow(ctx, `SELECT true,
  CASE WHEN jsonb_typeof(body->'files')='array' THEN body->'files' ELSE '[]'::jsonb END,
  jsonb_build_object('files', CASE WHEN jsonb_typeof(body->'metadata'->'files')='array' THEN body->'metadata'->'files' ELSE '[]'::jsonb END)
FROM catalogue.assets WHERE chain='cardano' AND unit=$1`, unit).Scan(&out.Listed, &out.Files, &out.Metadata)
	if errors.Is(err, pgx.ErrNoRows) {
		return AssetFilesRaw{}, nil
	}
	return out, err
}

// AssetImageGate reads one primary-key row. It never returns the image
// location itself: the proxy serves only what the catalogue already knows.
func (db *DB) AssetImageGate(ctx context.Context, unit string) (AssetImage, error) {
	var out AssetImage
	err := db.Pool.QueryRow(ctx, `SELECT COALESCE(image,'')<>'',
  lower(COALESCE(image,'')) ~ '\.gif([?#].*)?$' OR EXISTS (
    SELECT 1 FROM jsonb_array_elements(CASE WHEN jsonb_typeof(body->'files')='array' THEN body->'files' ELSE '[]'::jsonb END) f
    WHERE jsonb_typeof(f)='object' AND lower(f->>'mime')='image/gif')
FROM catalogue.assets WHERE chain='cardano' AND unit=$1`, unit).Scan(&out.Listed, &out.GIF)
	if errors.Is(err, pgx.ErrNoRows) {
		return AssetImage{}, nil
	}
	return out, err
}
