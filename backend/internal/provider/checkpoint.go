package provider

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

func matchCheckpoint(headers http.Header) (Point, bool) {
	slots, tags := headers.Values("X-Most-Recent-Checkpoint"), headers.Values("ETag")
	if len(slots) != 1 || len(tags) != 1 || len(slots[0]) == 0 || len(slots[0]) > 16 {
		return Point{}, false
	}
	for _, digit := range slots[0] {
		if digit < '0' || digit > '9' {
			return Point{}, false
		}
	}
	slot, err := strconv.ParseInt(slots[0], 10, 64)
	if err != nil || slot <= 0 {
		return Point{}, false
	}
	hash := tags[0]
	if len(hash) == 66 && hash[0] == '"' && hash[65] == '"' {
		hash = hash[1:65]
	}
	if !cardano.Hash.MatchString(hash) {
		return Point{}, false
	}
	return Point{Slot: slot, Hash: strings.ToLower(hash)}, true
}
