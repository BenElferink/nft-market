package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/media"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

type proof struct {
	Signature string `json:"signature"`
	Key       string `json:"key"`
	Timestamp int64  `json:"timestamp"`
}
type settingsRequest struct {
	proof
	Revision      int64  `json:"revision"`
	Title         string `json:"title"`
	Description   string `json:"description"`
	OwnerStakeKey string `json:"ownerStakeKey"`
	OwnerAddress  string `json:"ownerAddress"`
	RoyaltyBPS    int64  `json:"royaltyBps"`
	Logo          string `json:"logo"`
	Banner        string `json:"banner"`
	Twitter       string `json:"twitter"`
	Discord       string `json:"discord"`
	Website       string `json:"website"`
}

func fresh(t int64) bool {
	now := time.Now().UnixMilli()
	return t > 0 && t >= now-300000 && t <= now+30000
}

// Length prefixes keep multiline descriptions unambiguous without depending on
// language-specific JSON escaping. The browser uses UTF-8 byte lengths too.
func settingsMessage(p string, b settingsRequest) string {
	parts := []string{"cardano", p, strconv.FormatInt(b.Revision, 10), strconv.FormatInt(b.Timestamp, 10), b.Title, b.Description, b.OwnerStakeKey, b.OwnerAddress, strconv.FormatInt(b.RoyaltyBPS, 10), b.Logo, b.Banner, b.Twitter, b.Discord, b.Website}
	var out strings.Builder
	out.WriteString("aggro.settings.v2")
	for _, v := range parts {
		out.WriteByte('\n')
		out.WriteString(strconv.Itoa(len(v)))
		out.WriteByte(':')
		out.WriteString(v)
	}
	return out.String()
}
func resyncMessage(p string, timestamp int64) string {
	return strings.Join([]string{"aggro.resync.v2", "cardano", p, strconv.FormatInt(timestamp, 10)}, "\n")
}
func uploadMessage(p, kind, hash string, timestamp int64) string {
	return strings.Join([]string{"aggro.upload.v1", "cardano", p, kind, hash, strconv.FormatInt(timestamp, 10)}, "\n")
}
func (s *Server) liveOwner(ctx context.Context, p string) (string, string, int64, error) {
	release := s.Config.Public.Release
	if release == nil {
		return "", "", 0, unavailable("Collection ownership requires an installed contract release.")
	}
	if err := cardano.VerifyRelease(release); err != nil {
		return "", "", 0, err
	}
	if err := s.verify(ctx); err != nil {
		return "", "", 0, err
	}
	initialized, err := s.registryInitialized(ctx)
	if err != nil {
		return "", "", 0, err
	}
	if !initialized {
		return "", "", 0, unavailable("The contract registry is not initialized.")
	}
	unit := release.Scripts["registry"].Hash + p
	rows, err := s.Provider.ByUnit(ctx, unit)
	if err != nil {
		return "", "", 0, err
	}
	if len(rows) == 0 {
		return "", "", 0, unavailable("Publish the collection registry record before editing its settings.")
	}
	if len(rows) != 1 || rows[0].Address != release.Scripts["registry"].Address || rows[0].Quantity(unit).String() != "1" {
		return "", "", 0, unavailable("Collection ownership is ambiguous.")
	}
	current, err := s.Provider.Resolve(ctx, []cardano.Ref{rows[0].Ref})
	if err != nil || len(current) != 1 || current[0].Address != release.Scripts["registry"].Address || current[0].Quantity(unit).String() != "1" {
		return "", "", 0, unavailable("Collection chain ownership is stale. Retry after indexing catches up.")
	}
	u := current[0]
	if u.DatumType != "inline" || u.Datum == nil {
		return "", "", 0, unavailable("Collection registry must have a current inline datum.")
	}
	record, err := cardano.DecodeRegistry(u.Datum)
	if err != nil || record.Policy != p {
		return "", "", 0, unavailable("Invalid collection ownership record.")
	}
	address, err := cardano.FromKeys(record.Owner, record.Stake, release.Network)
	return cardano.Stake(address), address, record.RoyaltyBPS, err
}
func (s *Server) authorize(ctx context.Context, p, message string, b proof) (string, string, int64, error) {
	if !fresh(b.Timestamp) {
		return "", "", 0, publicError{401, "Owner signature expired. Sign again."}
	}
	stake, address, royalty, err := s.liveOwner(ctx, p)
	if err != nil {
		return "", "", 0, err
	}
	owner := stake
	if owner == "" {
		owner = address
	}
	if !cardano.VerifyCOSE(message, b.Signature, b.Key, owner) {
		return "", "", 0, publicError{403, "A signature from the current collection owner is required."}
	}
	return stake, address, royalty, nil
}
func validText(s string, max int, multiline bool) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return false
	}
	for _, r := range s {
		if r < 32 && !(multiline && (r == '\n' || r == '\t')) || r == 127 {
			return false
		}
	}
	return true
}
func validURL(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && len(raw) <= 2048
}
func (s *Server) approvedMedia(ctx context.Context, p, raw, existing string) bool {
	// A form opened before ipfs:// references were stored echoes the old
	// gateway URL; it is still the unchanged value.
	if raw == "" || indexer.SameMedia(raw, existing) {
		return true
	}
	prefix := strings.TrimRight(s.Config.Public.APIOrigin, "/") + "/media/"
	if !strings.HasPrefix(raw, prefix) {
		return false
	}
	id := strings.TrimPrefix(raw, prefix)
	if !regexp.MustCompile(`^[a-f0-9]{32}$`).MatchString(id) {
		return false
	}
	var approved bool
	err := s.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM media WHERE id=$1 AND object_key LIKE $2 AND object_version_id<>'' AND object_version_id<>'null')`, id, "cardano/"+p+"/%").Scan(&approved)
	return err == nil && approved
}

// storedMedia keeps the stored bytes when the echoed value is the same media in
// another form (an old gateway URL, a re-escaped path, another known gateway),
// so a save never writes a legacy form back over the canonical one.
func storedMedia(raw, existing string) string {
	if raw != "" && raw != existing && indexer.SameMedia(raw, existing) {
		return existing
	}
	return raw
}
func (s *Server) settings(r *http.Request) (any, error) {
	p, err := policy(r)
	if err != nil {
		return nil, err
	}
	var b settingsRequest
	if err = readJSON(r, &b, 120000); err != nil {
		return nil, err
	}
	if b.Revision < 0 || !validText(b.Title, 120, false) || !validText(b.Description, 4000, true) || !regexp.MustCompile(`^[a-zA-Z0-9_]{1,15}$`).MatchString(b.Twitter) || !(validURL(b.Discord) || regexp.MustCompile(`^@?[A-Za-z0-9_.-]{1,50}$`).MatchString(b.Discord)) || !validURL(b.Website) {
		return nil, invalid("Invalid collection settings.")
	}
	stake, address, royalty, err := s.authorize(r.Context(), p, settingsMessage(p, b), b.proof)
	if err != nil {
		return nil, err
	}
	if b.OwnerStakeKey != stake || b.OwnerAddress != address || b.RoyaltyBPS != royalty {
		return nil, publicError{409, "Ownership and royalties changed. Refresh the collection; these fields are updated on-chain."}
	}
	existing, err := s.DB.Collection(r.Context(), p)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, publicError{404, "Collection unavailable."}
	}
	existingLogo, existingBanner := store.String(existing, "logo"), store.String(existing, "banner")
	if !s.approvedMedia(r.Context(), p, b.Logo, existingLogo) || !s.approvedMedia(r.Context(), p, b.Banner, existingBanner) {
		return nil, invalid("Use approved media uploaded for this collection.")
	}
	b.Logo, b.Banner = storedMedia(b.Logo, existingLogo), storedMedia(b.Banner, existingBanner)
	socials := store.Document{"twitter": b.Twitter}
	if b.Discord != "" {
		socials["discord"] = b.Discord
	}
	if b.Website != "" {
		socials["website"] = b.Website
	}
	body := store.Document{"title": b.Title, "description": b.Description, "logo": b.Logo, "banner": b.Banner, "socials": socials, "titleOwnerSet": true, "mediaOwnerSet": true}
	err = s.DB.WithTx(r.Context(), func(tx pgx.Tx) error {
		result, err := tx.Exec(r.Context(), `UPDATE collections SET title=$3,description=$4,logo=$5,banner=$6,socials=$7::jsonb,title_owner_set=true,media_owner_set=true,cms_revision=cms_revision+1,updated_at=$8,body=body||$9::jsonb WHERE chain='cardano' AND policy_id=$1 AND cms_revision=$2`, p, b.Revision, b.Title, b.Description, b.Logo, b.Banner, store.JSON(socials), time.Now().UnixMilli(), store.JSON(body))
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return publicError{409, "Collection settings changed. Refresh and sign again."}
		}
		return store.RefreshCollectionMediaUnits(r.Context(), tx, p)
	})
	if err != nil {
		return nil, err
	}
	return s.collection(r)
}
func (s *Server) resync(r *http.Request) (any, error) {
	p, err := policy(r)
	if err != nil {
		return nil, err
	}
	var b proof
	if err = readJSON(r, &b, 16000); err != nil {
		return nil, err
	}
	message := resyncMessage(p, b.Timestamp)
	if _, _, _, err = s.authorize(r.Context(), p, message, b); err != nil {
		return nil, err
	}
	err = s.DB.WithTx(r.Context(), func(tx pgx.Tx) error {
		var status *string
		var epoch, marketEpoch int64
		err := tx.QueryRow(r.Context(), `SELECT sync_status,COALESCE(catalog_epoch,0),COALESCE((body->>'marketResyncEpoch')::bigint,0) FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, p).Scan(&status, &epoch, &marketEpoch)
		if errors.Is(err, pgx.ErrNoRows) {
			return publicError{404, "Collection unavailable."}
		}
		if err != nil {
			return err
		}
		if status != nil && (*status == "queued" || *status == "processing") {
			return publicError{409, "Collection sync already queued."}
		}
		now := time.Now().UnixMilli()
		if _, err := tx.Exec(r.Context(), `DELETE FROM signed_write_receipts WHERE created_at<$1`, now-360000); err != nil {
			return err
		}
		receipt := sha256.Sum256([]byte(message))
		result, err := tx.Exec(r.Context(), `INSERT INTO signed_write_receipts(id,created_at) VALUES($1,$2) ON CONFLICT DO NOTHING`, hex.EncodeToString(receipt[:]), now)
		if err != nil {
			return err
		}
		if result.RowsAffected() != 1 {
			return publicError{409, "This signed resync request was already used. Sign a new request."}
		}
		epoch++
		marketEpoch++
		_, err = tx.Exec(r.Context(), `UPDATE collections SET catalog_epoch=$2::bigint,catalog_cursor_slot=0,catalog_window=NULL,catalog_etag=NULL,catalog_gap_parked=false,catalog_retryable_errors=0,assets_complete=false,sync_status='queued',body=(body-ARRAY['catalogWindow','catalogEtag'])||jsonb_build_object('catalogGapParked',false,'catalogRetryableErrors',0,'catalogEpoch',$2::bigint,'marketResyncEpoch',$3::bigint,'marketSyncStatus','queued','catalogCursorSlot',0,'assetsComplete',false,'syncStatus','queued') WHERE chain='cardano' AND policy_id=$1`, p, epoch, marketEpoch)
		if err != nil {
			return err
		}
		if _, err = tx.Exec(r.Context(), `UPDATE index_sync_failures SET resolved_at=$2,retryable=false WHERE chain='cardano' AND pipeline='chain' AND policy_id=$1 AND resolved_at IS NULL`, p, time.Now().UnixMilli()); err != nil {
			return err
		}
		if _, err = queue.Enqueue(r.Context(), tx, "chain-indexer-policy", indexer.Work{Kind: "policy-window", Policy: p, Epoch: epoch}, fmt.Sprintf("resync-catalog:%s:%d", p, epoch), 0); err != nil {
			return err
		}
		_, err = queue.Enqueue(r.Context(), tx, "market-indexer", indexer.Work{Kind: "sync-market-policy", Policy: p, Epoch: marketEpoch}, fmt.Sprintf("resync-market:%s:%d", p, marketEpoch), 0)
		return err
	})
	return store.Document{"queued": err == nil}, err
}
func (s *Server) upload(r *http.Request) (any, error) {
	p, kind, hash := r.Header.Get("X-Upload-Policy"), r.Header.Get("X-Upload-Kind"), r.Header.Get("X-Upload-Hash")
	stamp, err := strconv.ParseInt(r.Header.Get("X-Upload-Timestamp"), 10, 64)
	if err != nil || r.Header.Get("X-Upload-Chain") != "cardano" || !cardano.Policy.MatchString(p) || !cardano.Hash.MatchString(hash) || (kind != "logo" && kind != "banner") {
		return nil, invalid("A current signed collection upload is required.")
	}
	b := proof{r.Header.Get("X-Upload-Signature"), r.Header.Get("X-Upload-Key"), stamp}
	message := uploadMessage(p, kind, hash, stamp)
	if _, _, _, err = s.authorize(r.Context(), p, message, b); err != nil {
		return nil, err
	}
	limit := int64(1500000)
	if kind == "banner" {
		limit = 5000000
	}
	r.Body = http.MaxBytesReader(nil, r.Body, limit+65536)
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, invalid("Use a multipart image upload.")
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" {
		return nil, invalid("One image file is required.")
	}
	data, err := io.ReadAll(io.LimitReader(part, limit+1))
	part.Close()
	if err != nil || int64(len(data)) > limit {
		return nil, invalid("Image exceeds the upload limit.")
	}
	mime, err := media.Sniff(data, part.Header.Get("Content-Type"), kind)
	if err != nil {
		return nil, invalid(err.Error())
	}
	if _, err = reader.NextPart(); err != io.EOF {
		return nil, invalid("Exactly one image file is allowed.")
	}
	sum := sha256.Sum256(data)
	if hash != hex.EncodeToString(sum[:]) {
		return nil, invalid("File does not match the owner signature.")
	}
	mediaURL, err := s.Media.Save(r.Context(), p, kind, hash, mime, data)
	if err != nil {
		return nil, unavailable(err.Error())
	}
	return store.Document{"url": mediaURL, "id": mediaURL[strings.LastIndex(mediaURL, "/")+1:]}, nil
}
