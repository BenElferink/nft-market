package nftcdn

import (
	"strings"
	"testing"
)

func TestParseFileIndex(t *testing.T) {
	for raw, want := range map[string]int{"0": 0, "7": 7, "10": 10, "255": 255} {
		if got, ok := ParseFileIndex(raw); !ok || got != want {
			t.Errorf("%q: %d %v", raw, got, ok)
		}
	}
	for _, raw := range []string{"", "00", "01", "256", "1000", "-1", "+1", "1.0", "0x1", "a", " 1", "١"} {
		if _, ok := ParseFileIndex(raw); ok {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestValidFilePath(t *testing.T) {
	for _, ok := range []string{"", "/", "/a", "/a/", "/a/b.js", "/img/a%20b.png", "/a-b_c~d!$&'()*+,;=:@", "/%C3%A9.png", "/.hidden", "/a..b"} {
		if !ValidFilePath(ok) {
			t.Errorf("rejected %q", ok)
		}
	}
	for _, bad := range []string{
		"a", "//", "/a//b", "//a", "/.", "/..", "/a/./b", "/a/../b", "/%2e", "/%2E%2e", "/.%2e", "/%252e%252e", "/%25252e%25252e", "/%2525252e%2525252e", "/a%25b", "/%25",
		"/a%2fb", "/a%2Fb", "/a%5cb", "/a%5Cb", "/a\\b", "/a%00b", "/a%0Ab", "/a%7fb", "/a%zz", "/a%2", "/a%", "/a b", "/a?b", "/a#b", "/a|b", "/a\"b", "/a<b", "/%ff", "/%c3",
		"/" + strings.Repeat("a", maxFilePath),
	} {
		if ValidFilePath(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestFileURLSignsTheWholeSubPath(t *testing.T) {
	s := ForNetwork("preprod", nil)
	unit := policy1 + "504154415445"
	fp, _ := Fingerprint(unit)
	got, ok := s.FileURL(unit, 3, "/dir/a%20b.js")
	if !ok || got != s.sign(fp, "/files/3/dir/a%20b.js", "") || !strings.HasPrefix(got, "https://"+fp+".preprod.nftcdn.io/files/3/dir/a%20b.js?tk=") {
		t.Fatalf("got %s", got)
	}
	other, _ := s.FileURL(unit, 3, "/dir/other.js")
	if other[strings.Index(other, "tk="):] == got[strings.Index(got, "tk="):] {
		t.Error("different sub-paths share a token")
	}
	if dir, _ := s.FileURL(unit, 0, "/"); !strings.Contains(dir, "/files/0/?tk=") {
		t.Errorf("directory form: %s", dir)
	}
	if bare, _ := s.FileURL(unit, 0, ""); !strings.Contains(bare, "/files/0?tk=") {
		t.Errorf("bare form: %s", bare)
	}
	preview := ForNetwork("preview", nil)
	if u, _ := preview.FileURL(unit, 1, "/"); u != "https://"+fp+".preview.nftcdn.io/files/1/" {
		t.Errorf("unsigned preview: %s", u)
	}
	for _, bad := range []struct {
		unit  string
		index int
		path  string
	}{{unit, -1, ""}, {unit, 256, ""}, {unit, 0, "/../x"}, {handle + "000643b068616e64", 0, ""}, {"zz", 0, ""}} {
		if _, ok := s.FileURL(bad.unit, bad.index, bad.path); ok {
			t.Errorf("accepted %+v", bad)
		}
	}
}
