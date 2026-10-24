package provider

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"golang.org/x/crypto/blake2b"
)

// ValidateDatum authenticates the exact wire bytes; re-encoding CBOR can change
// the hash of valid ledger data, so callers must retain the original encoding.
func ValidateDatum(hash, datum string) error {
	b, err := cardano.Bytes(datum)
	if err != nil || len(b) == 0 || len(b) > 100000 {
		return errors.New("invalid datum CBOR")
	}
	var value any
	if err := cardano.Decode(b, &value); err != nil {
		return errors.New("invalid datum CBOR")
	}
	sum := blake2b.Sum256(b)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), hash) {
		return errors.New("datum hash mismatch")
	}
	return nil
}

func (c *Client) resolveDatum(ctx context.Context, hash string) (string, error) {
	var failure error
	if c.Config.KupoURL != "" {
		var raw json.RawMessage
		err := c.Request(ctx, "GET", HTTPURL(c.Config.KupoURL)+"/datums/"+hash, c.Config.KupoKey, nil, &raw, 200000)
		if isAdmissionFailure(err) {
			return "", err
		}
		if err == nil && strings.TrimSpace(string(raw)) != "null" {
			var kupo struct {
				Datum string `json:"datum"`
			}
			if json.Unmarshal(raw, &kupo) != nil || kupo.Datum == "" {
				err = errors.New("invalid Kupo datum response")
			} else if err = ValidateDatum(hash, kupo.Datum); err == nil {
				return kupo.Datum, nil
			}
		}
		if err != nil && !isNotFound(err) {
			failure = err
		}
	}

	// Koios exposes published datum preimages; Ogmios supplies these through
	// chain sync, rather than a historical query-by-datum-hash endpoint.
	if c.Config.KoiosURL != "" {
		var rows []struct {
			Hash  string `json:"datum_hash"`
			Bytes string `json:"bytes"`
		}
		err := c.Request(ctx, "POST", strings.TrimRight(c.Config.KoiosURL, "/")+"/datum_info", "", map[string]any{"_datum_hashes": []string{hash}}, &rows, 200000)
		if isAdmissionFailure(err) {
			return "", err
		}
		if err == nil {
			if rows == nil {
				err = errors.New("invalid Koios datum response")
			}
			if len(rows) > 1 {
				err = errors.New("invalid Koios datum response")
			}
			if len(rows) == 1 {
				if !strings.EqualFold(rows[0].Hash, hash) {
					err = errors.New("Koios datum hash mismatch")
				} else {
					err = ValidateDatum(hash, rows[0].Bytes)
				}
				if err == nil {
					return rows[0].Bytes, nil
				}
			}
		}
		if err != nil {
			failure = err
		}
	}
	if c.BlockfrostEnabled() {
		var bf struct {
			CBOR string `json:"cbor"`
		}
		err := c.Blockfrost(ctx, "/scripts/datum/"+hash+"/cbor", &bf)
		if err == nil {
			if err = ValidateDatum(hash, bf.CBOR); err == nil {
				return bf.CBOR, nil
			}
		}
		if err != nil && !isNotFound(err) {
			failure = err
		}
	}
	if failure != nil {
		return "", failure
	}
	return "", ErrDatumUnavailable
}

func isNotFound(err error) bool {
	var status HTTPError
	return errors.As(err, &status) && status.Status == http.StatusNotFound
}
