package store

import (
	"regexp"
	"strings"
)

var editionPattern = regexp.MustCompile(`#\s*[0-9]`)
var stemPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\s*#\s*[0-9]+\s*/\s*[0-9]+\b`),
	regexp.MustCompile(`\s*\[\s*#\s*[0-9]+\s*\]`),
	regexp.MustCompile(`\s*\[\s*\]\s*$`),
	regexp.MustCompile(`\s*#\s*[0-9]+\b`),
	regexp.MustCompile(`\s+[0-9]+\s*/\s*[0-9]+\s*$`),
	regexp.MustCompile(`\s+[+-]?[0-9]+\s*[, ]\s*[+-]?[0-9]+\s*$`),
	regexp.MustCompile(`\s+[0-9]+\.[0-9]+\s*$`),
	regexp.MustCompile(`\s+0[0-9]+\s*$`),
	regexp.MustCompile(`(\p{L})0[0-9]+\s*$`),
	regexp.MustCompile(`[_-]0[0-9]+\s*$`),
	regexp.MustCompile(`_[0-9]+\s*$`),
	regexp.MustCompile(`(?i)\s+variant\s*[0-9]+\s*$`),
}
var nftSuffix = regexp.MustCompile(`(?i)\s+c?nft\s*$`)

// AssetStem preserves the existing title rules without reading every asset's
// metadata on every worker completion. Each immutable display stem is stored
// with the asset; the collection aggregates those small values atomically.
func AssetStem(name string) string {
	stem := strings.Join(strings.Fields(name), " ")
	edition := editionPattern.MatchString(stem)
	for pass := 0; pass < 8 && stem != ""; pass++ {
		old := stem
		for index, pattern := range stemPatterns {
			if !pattern.MatchString(stem) {
				continue
			}
			replacement := ""
			if index == 8 {
				replacement = "${1}"
			}
			next := strings.TrimSpace(pattern.ReplaceAllString(stem, replacement))
			if next != "" {
				stem = next
				break
			}
		}
		if stem == old && edition {
			next := strings.TrimSpace(nftSuffix.ReplaceAllString(stem, ""))
			if next != "" {
				stem = next
			}
		}
		if stem == old {
			break
		}
	}
	return stem
}
