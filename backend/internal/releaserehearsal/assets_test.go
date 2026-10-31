package releaserehearsal

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

const indexFixture = `<!doctype html><html><head><link rel="stylesheet" href="/assets/index-fixture_321.css"></head><body><div id="root"></div></body></html>`

func TestActualConsoleIndexAndReferencedCSSAreRequired(t *testing.T) {
	for name, scenario := range map[string]struct {
		index, asset, mime string
		assetCode          int
		pass               bool
	}{
		"served":          {indexFixture, `:root{color:white}`, "text/css; charset=utf-8", 200, true},
		"false200":        {`ok`, `:root{color:white}`, "text/css", 200, false},
		"emptyindex":      {"", `:root{color:white}`, "text/css", 200, false},
		"emptyasset":      {indexFixture, "", "text/css", 200, false},
		"whitespaceasset": {indexFixture, "  \n", "text/css", 200, false},
		"HTMLfallback":    {indexFixture, indexFixture, "text/html", 200, false},
		"redirect":        {indexFixture, `:root{color:white}`, "text/css", 302, false},
		"oversizeasset":   {indexFixture, strings.Repeat("x", maxResponse+1), "text/css", 200, false},
	} {
		t.Run(name, func(t *testing.T) {
			paths := []string{}
			client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host != consoleAddress {
					t.Fatal("external asset route selected")
				}
				paths = append(paths, r.URL.Path)
				body, mime, code := scenario.index, "text/html", 200
				if r.URL.Path != "/" {
					if r.URL.Path != "/assets/index-fixture_321.css" {
						t.Fatal("unbound asset requested", r.URL.Path)
					}
					body, mime, code = scenario.asset, scenario.mime, scenario.assetCode
				}
				return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Content-Type": []string{mime}}}, nil
			})
			c := &controller{client: client}
			if c.consoleAssets(context.Background()) != scenario.pass {
				t.Fatal("served index/asset proof differs", paths)
			}
		})
	}
}

func TestIndexReferencesCannotSelectExternalOrAmbiguousRoutes(t *testing.T) {
	for _, href := range []string{"https://example.invalid/assets/a.css", "//example.invalid/a.css", "/assets/../a.css", "/assets/a.css?secret=x", "/assets/a.css#x", "/assets/a%2Ecss", "/assets/sub/a.css"} {
		body := strings.Replace(indexFixture, "/assets/index-fixture_321.css", href, 1)
		if _, ok := indexCSSPath([]byte(body)); ok {
			t.Fatal("unsafe asset path accepted", href)
		}
	}
	for index, body := range []string{strings.Replace(indexFixture, `href="/assets/index-fixture_321.css"`, `href="/assets/index-fixture_321.css" href="/assets/other.css"`, 1), strings.Repeat(" ", maxResponse+1), strings.Replace(indexFixture, `<div id="root"></div>`, "", 1)} {
		if _, ok := indexCSSPath([]byte(body)); ok {
			t.Fatal("ambiguous/empty application document accepted", index)
		}
	}
}
