package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/media"
	"github.com/benelferink/nft-market/backend/internal/nftcdn"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// maxAssetFiles bounds the mapping held per unit in the gate cache.
const maxAssetFiles = nftcdn.MaxFileIndex + 1

// isAssetFilesPath reports whether the decoded path addresses
// /ipfs/asset/{unit}/files/{k}[/...]. The middleware and the null-Origin rule
// share it so the files routes are recognised exactly where the mux serves them.
func isAssetFilesPath(path string) bool {
	rest, ok := strings.CutPrefix(path, assetMediaPrefix)
	if !ok {
		return false
	}
	parts := strings.Split(rest, "/")
	return len(parts) >= 3 && parts[0] != "" && parts[1] == "files" && parts[2] != ""
}

// assetFile serves one file of a catalogued NFT (HTML document and its relative
// sub-resources, audio, video) through the server-side nftcdn signer, under the
// same rule as images: the browser only sees this API. k indexes the catalogue's
// files array; it is mapped to nftcdn's metadata index by the gate lookup.
func (s *Server) assetFile(proxy *media.AssetProxy) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
		// strict=false: a sandboxed HTML document has an opaque origin and loads
		// its relative sub-resources cross-site with no Referer and no Origin.
		if s.hotlinkBlocked(w, r, false) || !s.admitMedia(w, r) {
			return
		}
		unit := strings.ToLower(r.PathValue("unit"))
		k, kOK := nftcdn.ParseFileIndex(r.PathValue("k"))
		// The remainder is taken from the escaped path so encoded separators
		// stay visible to the validator (PathValue returns decoded text).
		parts := strings.Split(r.URL.EscapedPath(), "/")
		path := ""
		if len(parts) > 6 {
			path = "/" + strings.Join(parts[6:], "/")
		}
		if !cardano.Unit.MatchString(unit) || !kOK || !nftcdn.ValidFilePath(path) {
			mediaStatus(w, r, 404)
			return
		}
		if _, ok := nftcdn.Fingerprint(unit); !ok { // CIP-68 reference tokens
			mediaStatus(w, r, 404)
			return
		}
		if crawlerBlocked(w, r) {
			return
		}
		if s.NFTCDN == nil {
			mediaStatus(w, r, 503)
			return
		}
		verdict, err := s.assetFilesVerdict(r.Context(), unit)
		if err != nil {
			mediaStatus(w, r, 503)
			return
		}
		if !verdict.Listed || k >= len(verdict.FileIndex) || verdict.FileIndex[k] < 0 {
			mediaStatus(w, r, 404)
			return
		}
		upstream, ok := s.NFTCDN.FileURL(unit, int(verdict.FileIndex[k]), path)
		if !ok {
			mediaStatus(w, r, 404)
			return
		}
		w.Header().Set("X-Robots-Tag", "noindex") // NFT HTML documents are not search results
		proxy.ServeFile(w, r, upstream)
	}
}

func (s *Server) assetFilesVerdict(ctx context.Context, unit string) (store.AssetImage, error) {
	return s.cachedAssetLookup(&s.assetFiles, "f:"+unit, unit, func() AssetGate {
		if s.AssetFilesGate != nil {
			return s.AssetFilesGate
		}
		if s.DB == nil {
			return nil
		}
		return func(ctx context.Context, unit string) (store.AssetImage, error) {
			raw, err := s.DB.AssetFilesGate(ctx, unit)
			if err != nil || !raw.Listed {
				return store.AssetImage{}, err
			}
			return store.AssetImage{Listed: true, FileIndex: assetFileIndex(raw.Files, raw.Metadata)}, nil
		}
	})
}

// assetFileIndex maps each catalogue files[k] to the index of the first raw
// metadata files entry that normalizes to the same src, or -1. The catalogue's
// files list is built by indexer.Metadata: an image-derived entry may be
// synthesized at position 0 and entries are deduplicated by src, so positions
// differ from the on-chain array; matching by src recovers the on-chain index
// nftcdn addresses. An entry with no match (for example a synthesized image
// that is not in the metadata files array) maps to -1 and is a 404.
func assetFileIndex(filesJSON, metadataJSON []byte) []int16 {
	var files []struct {
		Src string `json:"src"`
	}
	var metadata any
	if json.Unmarshal(filesJSON, &files) != nil || json.Unmarshal(metadataJSON, &metadata) != nil {
		return nil
	}
	sources := indexer.MetadataFileSources(metadata)
	// Catalogue rows written before ipfs:// references hold gateway URLs; the
	// raw side now yields ipfs://. Compare both in the canonical form.
	if len(files) > maxAssetFiles {
		files = files[:maxAssetFiles]
	}
	out := make([]int16, len(files))
	for k, f := range files {
		out[k] = -1
		if f.Src == "" {
			continue
		}
		want := indexer.MediaKey(f.Src)
		for i, src := range sources {
			if i > nftcdn.MaxFileIndex {
				break
			}
			if src != "" && indexer.MediaKey(src) == want {
				out[k] = int16(i)
				break
			}
		}
	}
	return out
}
