package store

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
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

// DeriveCollectionTitle is the title RefreshLockedCollection stores for a
// collection without an owner title: the single shared stem, else the common
// stem of the sorted extremes, else "Policy xxxxxxxx". stems, stem, first and
// last aggregate the stored collection_stem of the policy's non-reference
// assets. RefreshLockedCollection derives the same title in SQL; the
// collection-title-refresh operator command calls this function, and a test
// compares its result with the refresh job's for every fixture policy.
func DeriveCollectionTitle(policy string, stems int, stem, first, last string) string {
	if stems == 1 {
		return stem
	}
	if title := commonCollectionStem(first, last); title != "" {
		return title
	}
	return "Policy " + policy[:min(8, len(policy))]
}

// commonCollectionStem is a fallback for disagreeing display stems. first and
// last are the minimum and maximum stems in C (byte) collation, so every live
// stem sorts between them and shares their common prefix. Exact stems and
// owner titles retain precedence in RefreshLockedCollection.
//
// The prefix is cut where a name could not continue a word, and inner
// punctuation is kept ("HOSKY C(ash Grab)NFT"). A cut after a letter or digit
// is accepted only when every character that could follow it in the sorted
// range is a digit or the end of the name, so "Kong1".."Kong9" and
// "Kong".."Kong8888" give "Kong" while "Kong".."Kongz 1" and "Berry".."BerryBlue"
// give nothing. Trailing edition labels such as "x:" are dropped.
func commonCollectionStem(first, last string) string {
	a, b := []rune(first), []rune(last)
	shared := 0
	for shared < len(a) && shared < len(b) && a[shared] == b[shared] {
		shared++
	}
	cut := shared
	if first != last {
		for cut > 0 && !validStemCut(a, b, cut, shared) {
			cut--
		}
	}
	raw := a[:cut]
	if first != last && cut > 0 && unicode.IsLetter(raw[cut-1]) {
		raw = dropStemLabelToken(raw)
	}
	prefix := dropUnmatchedOpeningQuote(trimStemTail(string(raw), first, last))
	letters := 0
	for _, r := range prefix {
		if unicode.IsLetter(r) {
			letters++
		}
	}
	if letters < 3 {
		return ""
	}
	switch strings.ToLower(prefix) {
	case "the", "nft", "nfts", "token", "tokens", "asset", "assets", "cardano", "collection":
		return ""
	}
	return prefix
}

// dropStemLabelToken handles a cut made directly between a letter and digits
// ("Karavahana p2".."p7", "SparKs No1"): when the last token, after a space, "#"
// or "_", is a single letter or a label word, it is an edition marker and is
// dropped. Other separators keep it ("Cardi-B", "He's", "D.O.C").
func dropStemLabelToken(r []rune) []rune {
	i := len(r)
	for i > 0 && r[i-1] != ' ' && r[i-1] != '#' && r[i-1] != '_' && r[i-1] != '\t' {
		i--
	}
	if i == 0 {
		return r
	}
	token := string(r[i:])
	if utf8.RuneCountInString(token) == 1 || stemLabelWords[strings.ToLower(token)] {
		return r[:i]
	}
	return r
}

// dropUnmatchedOpeningQuote removes a leading quote that nothing closes.
func dropUnmatchedOpeningQuote(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	closer := map[rune]rune{'“': '”', '‘': '’', '"': '"', '«': '»', '„': '“'}
	c, ok := closer[r]
	if !ok || strings.ContainsRune(s[size:], c) {
		return s
	}
	return strings.Join(strings.Fields(s[size:]), " ")
}

// trimStemTail removes what cannot end a title until nothing more changes:
// trailing runes that are not letters, numbers or marks (except a closing
// bracket that balances an opener inside the title), then a trailing edition
// label such as "x:", "ID: #" or "(x:" and any "label:number" pair before it.
//
// A label is dropped only when its value, read from both full extremes, is an
// edition or coordinate (an optionally signed number, or "#..."), so
// "Dragon Ball Z: Goku" and "Project X: Alpha" keep their last word. A single
// lowercase letter is a label; an uppercase one only next to another
// letter:number pair ("X:1 Y:2").
func trimStemTail(s, first, last string) string {
	for {
		before := s
		if m := stemLabel.FindStringSubmatchIndex(s); m != nil && len(first) >= m[5] && len(last) >= m[5] {
			token := s[m[4]:m[5]]
			if stemLabelToken(token, s[:m[2]], first[m[5]+1:], last[m[5]+1:]) {
				s = s[:m[2]]
			}
		}
		s = trimNonWordTail(s)
		if s == before {
			return strings.Join(strings.Fields(s), " ")
		}
	}
}

var stemEditionValue = regexp.MustCompile(`^\s*([+-]\s*)?\p{Nd}|^\s*#`)
var stemNextPair = regexp.MustCompile(`^\S*\s+[A-Za-z]\s*[:=]\s*[+-]?\p{Nd}`)
var stemPrevPair = regexp.MustCompile(`[A-Za-z]\s*[:=]\s*[+-]?\p{Nd}\S*\s+$`)

// stemLabelToken reports whether token (followed by values a and b in the two
// extremes, preceded by before) is an edition label to drop.
func stemLabelToken(token, before, a, b string) bool {
	if !stemEditionValue.MatchString(a) || !stemEditionValue.MatchString(b) {
		return false
	}
	r, size := utf8.DecodeRuneInString(token)
	if size == len(token) { // one letter
		if r >= 'a' && r <= 'z' {
			return true
		}
		return unicode.IsUpper(r) && r < 0x80 && (stemPrevPair.MatchString(before) || stemNextPair.MatchString(a) && stemNextPair.MatchString(b))
	}
	return stemLabelWords[strings.ToLower(token)]
}

var closingBracket = map[rune]rune{')': '(', ']': '[', '}': '{', '>': '<'}

func trimNonWordTail(s string) string {
	for {
		r, size := utf8.DecodeLastRuneInString(s)
		if size == 0 || stemWordRune(r) && r != utf8.RuneError {
			return s
		}
		if opener, ok := closingBracket[r]; ok && strings.Count(s, string(opener)) >= strings.Count(s, string(r)) {
			return s
		}
		s = s[:len(s)-size]
	}
}

var stemLabel = regexp.MustCompile(`(^|[\s(\[{<])([^\s:=()\[\]{}<>]+)[:=][^\p{L}\p{N}]*\p{N}*[^\p{L}\p{N}]*$`)
var stemLabelWords = map[string]bool{"id": true, "no": true, "nr": true, "num": true, "lat": true, "lon": true, "lng": true, "row": true, "col": true}

func stemWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

// validStemCut reports whether cutting both names after k runes is safe, given
// that they share their first `shared` runes. After a letter the cut is safe
// only when everything that follows it in the shared prefix is digits and each
// name then ends or continues with a digit, so "Kong1".."Kong19" cut to "Kong"
// but "Web3Kitty".."Web3Kitty 12" never cut inside "Web3Kitty".
func validStemCut(a, b []rune, k, shared int) bool {
	before := a[k-1]
	if !stemWordRune(before) {
		return true
	}
	if unicode.IsNumber(before) {
		return false // another digit may sort between any two digits
	}
	isDigit := func(r rune) bool { return r >= '0' && r <= '9' }
	for _, r := range a[k:shared] {
		if !isDigit(r) {
			return false
		}
	}
	for _, name := range [][]rune{a, b} {
		if shared < len(name) && !isDigit(name[shared]) {
			return false
		}
	}
	return true
}
