package api

import (
	"net/http"
	"strings"
)

// robotsTxt keeps crawlers off the API. Link-preview fetchers stay allowed on
// the media routes because storefront og:image tags point at /ipfs/asset/* and
// /ipfs/{cid}. Under RFC 9309 an agent obeys only its most specific group, so
// the preview group repeats its own rules and every other agent gets "*".
const robotsTxt = `User-agent: Twitterbot
User-agent: facebookexternalhit
User-agent: LinkedInBot
User-agent: Slackbot
User-agent: Discordbot
User-agent: TelegramBot
User-agent: WhatsApp
Allow: /ipfs/asset/
Allow: /ipfs/
Disallow: /

User-agent: *
Disallow: /
`

func (s *Server) robots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	if r.Method != http.MethodHead {
		_, _ = w.Write([]byte(robotsTxt))
	}
}

// blockedCrawlers are AI and bulk crawler product tokens refused on the asset
// routes before any catalogue lookup: each cold miss holds the single lookup
// slot, which queues real visitors' lookups behind the crawler. Preview
// fetchers (Twitterbot, Slackbot, ...) must never be added.
var blockedCrawlers = []string{"claudebot", "gptbot", "ccbot", "bytespider", "perplexitybot", "amazonbot", "meta-externalagent"}

// crawlerBlocked writes a non-cacheable 403 for a listed crawler and reports
// true. Vary: User-Agent keeps a shared cache from handing it to anyone else.
func crawlerBlocked(w http.ResponseWriter, r *http.Request) bool {
	ua := strings.ToLower(r.Header.Get("User-Agent"))
	for _, token := range blockedCrawlers {
		if strings.Contains(ua, token) {
			w.Header().Set("Vary", "User-Agent")
			mediaStatus(w, r, 403)
			return true
		}
	}
	return false
}
