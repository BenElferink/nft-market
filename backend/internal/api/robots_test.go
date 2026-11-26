package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// robotsAllows is a small RFC 9309 matcher: the agent obeys only the group with
// the longest matching product token (or "*"), and within it the longest
// matching path rule wins, Allow winning a tie. Paths here have no wildcards.
func robotsAllows(body, agent, path string) bool {
	type group struct {
		agents []string
		rules  [][2]string
	}
	var groups []*group
	var cur *group
	inAgents := false
	for _, line := range strings.Split(body, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		key, value = strings.ToLower(strings.TrimSpace(key)), strings.TrimSpace(value)
		switch key {
		case "user-agent":
			if !inAgents {
				cur = &group{}
				groups = append(groups, cur)
			}
			cur.agents = append(cur.agents, strings.ToLower(value))
			inAgents = true
		case "allow", "disallow":
			inAgents = false
			if cur != nil {
				cur.rules = append(cur.rules, [2]string{key, value})
			}
		}
	}
	var best *group
	bestLen := -1
	for _, g := range groups {
		for _, a := range g.agents {
			if a == "*" && bestLen < 0 {
				best, bestLen = g, 0
			} else if a != "*" && strings.Contains(strings.ToLower(agent), a) && len(a) > bestLen {
				best, bestLen = g, len(a)
			}
		}
	}
	if best == nil {
		return true
	}
	allowed, matched := true, -1
	for _, r := range best.rules {
		if r[1] == "" || !strings.HasPrefix(path, r[1]) {
			continue
		}
		if len(r[1]) > matched || (len(r[1]) == matched && r[0] == "allow") {
			allowed, matched = r[0] == "allow", len(r[1])
		}
	}
	return allowed
}

func TestRobotsTxtKeepsCrawlersOffButNotLinkPreviews(t *testing.T) {
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, okUpstream)
	w := h.get("/robots.txt", nil)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") || !strings.Contains(w.Header().Get("Cache-Control"), "max-age=86400") {
		t.Fatalf("robots.txt: %d %v", w.Code, w.Header())
	}
	body := w.Body.String()
	media := "/ipfs/asset/" + assetTestUnit + "/thumb512"
	for _, agent := range []string{"Twitterbot/1.0", "facebookexternalhit/1.1", "LinkedInBot/1.0", "Slackbot-LinkExpanding 1.0", "Discordbot/2.0", "TelegramBot", "WhatsApp/2"} {
		if !robotsAllows(body, agent, media) || !robotsAllows(body, agent, "/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ") || robotsAllows(body, agent, "/home") {
			t.Fatalf("%s: preview fetchers may read media only", agent)
		}
	}
	for _, agent := range []string{"Mozilla/5.0 (compatible; ClaudeBot/1.0)", "GPTBot/1.1", "Googlebot-Image/1.0", "SomeBot"} {
		for _, path := range []string{media, "/ipfs/asset/" + assetTestUnit + "/large", "/assets", "/home"} {
			if robotsAllows(body, agent, path) {
				t.Fatalf("%s allowed on %s", agent, path)
			}
		}
	}
}

func TestCrawlerBackstopRefusesBeforeCatalogueLookup(t *testing.T) {
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, okUpstream)
	for _, path := range []string{"/ipfs/asset/" + assetTestUnit + "/large", "/ipfs/asset/" + assetTestUnit + "/files/0"} {
		for _, ua := range []string{"Mozilla/5.0 (compatible; ClaudeBot/1.0; +claudebot@anthropic.com)", "GPTBot/1.1", "CCBot/2.0", "Bytespider", "PerplexityBot/1.0", "Amazonbot/0.1", "meta-externalagent/1.1"} {
			w := h.get(path, map[string]string{"User-Agent": ua})
			if w.Code != 403 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Vary") != "User-Agent" || w.Header().Get("X-Robots-Tag") != "noindex" {
				t.Fatalf("%s %s: %d %v", path, ua, w.Code, w.Header())
			}
		}
	}
	if h.lookups.Load() != 0 || h.calls.Load() != 0 {
		t.Fatalf("crawler reached the catalogue (%d) or upstream (%d)", h.lookups.Load(), h.calls.Load())
	}
	for _, ua := range []string{"Twitterbot/1.0", "Slackbot-LinkExpanding 1.0", "Mozilla/5.0 Safari", ""} {
		w := h.get("/ipfs/asset/"+assetTestUnit+"/thumb512", map[string]string{"User-Agent": ua})
		if w.Code != http.StatusOK || w.Header().Get("X-Robots-Tag") != "" {
			t.Fatalf("%q: %d %v", ua, w.Code, w.Header())
		}
	}
	if w := h.get("/ipfs/asset/"+assetTestUnit+"/thumb999", nil); w.Code != 404 || w.Header().Get("X-Robots-Tag") != "noindex" {
		t.Fatalf("errors carry noindex: %d %v", w.Code, w.Header())
	}
}
