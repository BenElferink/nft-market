package releaserehearsal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

var consoleCSSPath = regexp.MustCompile(`^/assets/[A-Za-z0-9_-]{1,100}\.css$`)
var consoleHrefAttribute = regexp.MustCompile(`(?i)[ \t\r\n]href[ \t\r\n]*=`)

// The CSS name is bound to the HTML actually served by this image. There are
// no literal build filenames, external references, path traversal or redirects.
func indexCSSPath(body []byte) (string, bool) {
	if len(body) == 0 || len(body) > maxResponse {
		return "", false
	}
	tokens := html.NewTokenizer(bytes.NewReader(body))
	hasHTML, hasRoot := false, false
	asset := ""
	for count := 0; count < 2000; count++ {
		switch tokens.Next() {
		case html.ErrorToken:
			return asset, tokens.Err() == io.EOF && hasHTML && hasRoot && asset != ""
		case html.StartTagToken, html.SelfClosingTagToken:
			rawTag := append([]byte(nil), tokens.Raw()...)
			token := tokens.Token()
			if token.Data == "html" {
				hasHTML = true
			}
			if token.Data == "div" {
				for _, attribute := range token.Attr {
					if attribute.Key == "id" && attribute.Val == "root" {
						hasRoot = true
					}
				}
			}
			if token.Data != "link" {
				continue
			}
			rel, href := "", ""
			hrefs := 0
			for _, attribute := range token.Attr {
				if attribute.Key == "rel" {
					rel = attribute.Val
				}
				if attribute.Key == "href" {
					href = attribute.Val
					hrefs++
				}
			}
			if rel == "stylesheet" {
				if hrefs != 1 || len(consoleHrefAttribute.FindAllIndex(rawTag, -1)) != 1 || !consoleCSSPath.MatchString(href) {
					return "", false
				}
				if asset == "" {
					asset = href
				}
			}
		}
	}
	return "", false
}

func (c *controller) consoleAssets(ctx context.Context) bool {
	get := func(path, contentType string) ([]byte, bool) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+consoleAddress+path, nil)
		if err != nil {
			return nil, false
		}
		response, err := c.client.Do(req)
		if err != nil {
			return nil, false
		}
		defer response.Body.Close()
		body, err := io.ReadAll(io.LimitReader(response.Body, maxResponse+1))
		actualType := strings.ToLower(strings.TrimSpace(strings.Split(response.Header.Get("Content-Type"), ";")[0]))
		return body, err == nil && response.StatusCode == http.StatusOK && actualType == contentType && len(body) <= maxResponse && len(bytes.TrimSpace(body)) > 0
	}
	body, ok := get("/", "text/html")
	if !ok {
		return false
	}
	asset, ok := indexCSSPath(body)
	if !ok {
		return false
	}
	_, ok = get(asset, "text/css")
	return ok
}
