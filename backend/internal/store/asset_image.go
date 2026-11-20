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
