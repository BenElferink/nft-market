package store

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Key ranges survive deletions between index and page reads. Pages have ample
// growth room; overflow fails explicitly instead of silently dropping URLs.
const sitemapAssets = `SELECT unit FROM assets WHERE chain='cardano' AND ` + nftSQL + `
UNION SELECT l.unit FROM listings l WHERE l.chain='cardano' AND NOT(l.body ? 'marketOrder') AND l.body->'asset'->>'quantity'='1'
 AND substring(l.unit,57,8) NOT IN ('000643b0','0014df10','001bc280')
 AND NOT EXISTS (SELECT 1 FROM assets a WHERE a.chain=l.chain AND a.unit=l.unit)`
const sitemapKeys = `SELECT 'collection' AS kind,policy_id AS key FROM collections WHERE chain='cardano' AND nft_count>0
UNION ALL SELECT 'asset',unit FROM (` + sitemapAssets + `) assets`

// SitemapRanges scans every key, so it has no deadline of its own: the API runs
// it off the request path under its own timeout and caches the result.
func (db *DB) SitemapRanges(ctx context.Context) ([]Document, error) {
	rows, err := db.Documents(ctx, `WITH keys AS (`+sitemapKeys+`), numbered AS (
 SELECT kind,key,row_number() OVER (PARTITION BY kind ORDER BY key) AS n FROM keys
), bounds AS (SELECT kind,max(key) AS through FROM numbered GROUP BY kind,(n-1)/5000)
 SELECT jsonb_build_object('after',COALESCE(kind||':'||lag(through) OVER (PARTITION BY kind ORDER BY through),''),'through',kind||':'||through)
 FROM bounds ORDER BY kind,through LIMIT 10001`)
	if err == nil && len(rows) > 10000 {
		return nil, errors.New("sitemap index exceeds its safe limit")
	}
	return rows, err
}

func (db *DB) SitemapPage(ctx context.Context, after, through string) ([]Document, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	kind, upper, ok := strings.Cut(through, ":")
	if !ok {
		return nil, errors.New("invalid sitemap range")
	}
	lower := ""
	if after != "" {
		var lowerKind string
		lowerKind, lower, ok = strings.Cut(after, ":")
		if !ok || kind != lowerKind {
			return nil, errors.New("mixed sitemap range")
		}
	}
	var query string
	switch kind {
	case "collection":
		query = `SELECT jsonb_build_object('key','collection:'||policy_id) FROM collections
 WHERE chain='cardano' AND nft_count>0 AND policy_id>$1 AND policy_id<=$2 ORDER BY policy_id LIMIT 50001`
	case "asset":
		query = `SELECT jsonb_build_object('key','asset:'||unit) FROM (` + sitemapAssets + `) assets
 WHERE unit>$1 AND unit<=$2 ORDER BY unit LIMIT 50001`
	default:
		return nil, errors.New("invalid sitemap kind")
	}
	rows, err := db.Documents(ctx, query, lower, upper)
	if err == nil && len(rows) > 50000 {
		return nil, errors.New("sitemap range grew beyond its limit; refresh the index")
	}
	return rows, err
}
