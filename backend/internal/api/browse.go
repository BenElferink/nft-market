package api

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func browseOptions(q url.Values, collections bool) (store.BrowseOptions, error) {
	o := store.BrowseOptions{Query: strings.ToLower(strings.TrimSpace(q.Get("q"))), Policy: q.Get("policy"), Sort: q.Get("sort"), Direction: q.Get("dir"), Venue: q.Get("venue"), View: q.Get("view"), Traits: []store.Document{},
		Limit: boundedInt(q.Get("limit"), 50, 1, 100), Offset: boundedInt(q.Get("offset"), 0, 0, 500000)}
	if raw := q.Get("offset"); raw != "" {
		offset, err := strconv.Atoi(raw)
		if err != nil || offset < 0 || offset > 500000 {
			return o, invalid("Invalid browse offset.")
		}
		o.Offset = offset
	}
	if utf8.RuneCountInString(o.Query) > 200 || strings.ContainsRune(o.Query, 0) {
		return o, invalid("Search must be at most 200 characters and contain no NUL.")
	}
	if o.Direction == "" {
		if collections {
			o.Direction = "desc"
		} else {
			o.Direction = "asc"
		}
	}
	if o.Direction != "asc" && o.Direction != "desc" {
		return o, invalid("Invalid sort direction.")
	}
	if collections {
		o.Limit = boundedInt(q.Get("limit"), 100, 1, 500)
		if o.Policy == "" {
			o.Policy = "all"
		}
		if o.Policy != "all" && o.Policy != "open" && o.Policy != "locked" {
			return o, invalid("Invalid policy filter.")
		}
		if o.Sort == "" {
			o.Sort = "volume"
		}
		if o.Sort != "volume" && o.Sort != "floor" && o.Sort != "title" {
			return o, invalid("Invalid collection sort.")
		}
	} else {
		if o.Sort == "" {
			o.Sort = "price"
		}
		if o.Sort != "price" && o.Sort != "name" {
			return o, invalid("Invalid asset sort.")
		}
		if o.View == "" {
			o.View = "all"
		}
		if o.View != "all" && o.View != "assets" && o.View != "offers" {
			return o, invalid("Invalid collection view.")
		}
		// Assets page by nextAssetCursor (#267); offset stays for offers and for
		// storefront builds that still send it, bounded by the feed's ceiling.
		if o.Offset > store.MaxDeskOffset {
			return o, invalid("Invalid browse offset.")
		}
		if q.Has("cursor") {
			o.Cursor = q.Get("cursor")
			if o.Cursor == "" || q.Has("offset") || o.View != "assets" {
				return o, invalid("Invalid desk cursor.")
			}
		}
		switch o.Venue {
		case "", "aggro", "jpg-v2", "jpg-v3", "wayup", "flipr", "jamonbread", "crashr", "tokhun", "cnftio", "genesishouse", "tokenriot", "spacebudz":
		default:
			return o, invalid("Invalid venue filter.")
		}
		if raw := q.Get("traits"); raw != "" {
			if len(raw) > 16000 || json.Unmarshal([]byte(raw), &o.Traits) != nil || len(o.Traits) > 20 {
				return o, invalid("Invalid trait filters.")
			}
			for _, t := range o.Traits {
				key, keyOK := t["trait"].(string)
				value, valueOK := t["value"].(string)
				if len(t) != 2 || !keyOK || !valueOK || key == "" || value == "" || len(key) > 512 || len(value) > 512 || strings.ContainsRune(key+value, 0) {
					return o, invalid("Invalid trait filters.")
				}
			}
			if o.Traits == nil {
				o.Traits = []store.Document{}
			}
		}
	}
	return o, nil
}
