package admin

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// all: keeps the later console export's _next assets embeddable. Docker copies
// that export over webdist before go build; this placeholder lets the package
// compile before that copy.
//
//go:embed all:webdist
var webFS embed.FS

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if rel == "." {
		rel = ""
	}
	if rel == "" {
		writeAsset(w, "index.html")
		return
	}
	if rel == "api" || strings.HasPrefix(rel, "api/") || strings.Contains(rel, "..") {
		respond(w, http.StatusNotFound, messageBody{Error: "Not found."})
		return
	}
	name := path.Join("webdist", rel)
	info, err := fs.Stat(webFS, name)
	if err != nil || info.IsDir() {
		writeAsset(w, "index.html")
		return
	}
	writeAsset(w, rel)
}

func writeAsset(w http.ResponseWriter, name string) {
	body, err := webFS.ReadFile(path.Join("webdist", name))
	if err != nil {
		http.Error(w, "console shell unavailable", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", contentType(name))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if name == "index.html" {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", "public, max-age=300")
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func contentType(name string) string {
	switch path.Ext(name) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json":
		return "application/json; charset=utf-8"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		return "font/woff2"
	default:
		return "application/octet-stream"
	}
}
