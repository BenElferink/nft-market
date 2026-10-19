package admin

import (
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strconv"
)

func pipelineLimit(r *http.Request) (int, error) {
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			return 0, ErrInvalidObservationRequest
		}
		return n, nil
	}
	return 50, nil
}
func (s *Server) pipelineChildren(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, err := pipelineLimit(r)
	if err != nil || q.Get("parent") == "" || len(q.Get("parent")) > 2048 || len(q.Get("cursor")) > 2048 || len(q.Get("state")) > 40 {
		reply(w, 400, map[string]string{"error": "Invalid pipeline request."})
		return
	}
	page, err := s.PipelineChildren(r.Context(), q.Get("parent"), q.Get("cursor"), q.Get("state"), limit)
	pipelineReply(w, page, err)
}
func (s *Server) pipelineNode(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" || len(id) > 2048 {
		reply(w, 400, map[string]string{"error": "Invalid pipeline node."})
		return
	}
	node, err := s.PipelineNode(r.Context(), id)
	pipelineReply(w, node, err)
}
func pipelineReply(w http.ResponseWriter, value any, err error) {
	if err == nil {
		reply(w, 200, value)
		return
	}
	if errors.Is(err, ErrInvalidObservationRequest) {
		reply(w, 400, map[string]string{"error": "Invalid pipeline request."})
		return
	}
	if errors.Is(err, pgx.ErrNoRows) {
		reply(w, 404, map[string]string{"error": "Pipeline evidence is no longer available."})
		return
	}
	reply(w, 503, map[string]string{"error": "Pipeline evidence is unavailable."})
}
func (s *Server) databaseActivity(w http.ResponseWriter, r *http.Request) {
	o, err := s.Observe(r.Context(), "databaseActivity")
	if err != nil {
		reply(w, 503, map[string]string{"error": "Database activity is unavailable."})
		return
	}
	reply(w, 200, o)
}
func (s *Server) databaseStorage(w http.ResponseWriter, r *http.Request) {
	o, err := s.Observe(r.Context(), "infrastructure")
	if err != nil {
		reply(w, 503, map[string]string{"error": "Storage evidence is unavailable."})
		return
	}
	if string(o.Data) == "null" || len(o.Data) == 0 {
		reply(w, 200, o)
		return
	}
	var sample struct {
		PVCs []PVC `json:"pvcs"`
	}
	if err = json.Unmarshal(o.Data, &sample); err != nil {
		reply(w, 503, map[string]string{"error": "Storage evidence is unavailable."})
		return
	}
	volumes := []PVC{}
	for _, v := range sample.PVCs {
		if v.Namespace == "postgres" {
			volumes = append(volumes, v)
		}
	}
	o.Data, _ = json.Marshal(map[string]any{"volumes": volumes})
	reply(w, 200, o)
}
