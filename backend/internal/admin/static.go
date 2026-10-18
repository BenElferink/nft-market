package admin

import (
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strings"
)

func ValidateAssets(assets fs.FS) error {
	file, e := assets.Open("index.html")
	if e != nil {
		return e
	}
	defer file.Close()
	stat, e := file.Stat()
	if e != nil {
		return e
	}
	if !stat.Mode().IsRegular() || stat.Size() == 0 || stat.Size() > 1<<20 {
		return errors.New("invalid console document")
	}
	body, e := io.ReadAll(io.LimitReader(file, (1<<20)+1))
	if e != nil {
		return e
	}
	references := regexp.MustCompile(`(?:src|href)="(/assets/[^"?#]+)"`).FindAllSubmatch(body, -1)
	if len(references) == 0 {
		return errors.New("console document has no compiled assets")
	}
	for _, match := range references {
		name := strings.TrimPrefix(string(match[1]), "/")
		if !fs.ValidPath(name) {
			return errors.New("invalid console asset reference")
		}
		info, e := fs.Stat(assets, name)
		if e != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return errors.New("compiled console asset is unavailable")
		}
	}
	return nil
}
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(405)
		return
	}
	if r.URL.Path == "/api" || strings.HasPrefix(r.URL.Path, "/api/") {
		reply(w, 404, map[string]string{"error": "Not found."})
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if strings.Contains(name, "\\") || strings.Contains(name, "\x00") || strings.Contains(name, "..") || strings.HasPrefix(name, ".") {
		http.NotFound(w, r)
		return
	}
	if name == "" {
		name = "index.html"
	}
	if !fs.ValidPath(name) {
		http.NotFound(w, r)
		return
	}
	file, e := s.Assets.Open(name)
	if e != nil {
		if path.Ext(name) != "" {
			http.NotFound(w, r)
			return
		}
		name = "index.html"
		file, e = s.Assets.Open(name)
	}
	if e != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	stat, e := file.Stat()
	if e != nil || stat.IsDir() {
		http.NotFound(w, r)
		return
	}
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	w.WriteHeader(200)
	if r.Method != "HEAD" {
		_, _ = io.Copy(w, file)
	}
}
