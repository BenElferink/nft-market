package capacity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"google.golang.org/api/idtoken"
)

var serviceAccountRE = regexp.MustCompile(`^[a-z][a-z0-9-]{4,62}@[a-z][a-z0-9-]{3,62}\.iam\.gserviceaccount\.com$`)

type HTTPConfig struct {
	Target             Target
	Audience           string
	CallerIdentity     string
	ControllerIdentity string
	AllowMutations     bool
}

func LoadHTTPConfig() (HTTPConfig, error) {
	var c HTTPConfig
	var err error
	if c.Target, err = LoadTarget(); err != nil {
		return c, err
	}
	c.Audience = os.Getenv("CAPACITY_AUDIENCE")
	c.CallerIdentity = os.Getenv("CAPACITY_CALLER_SERVICE_ACCOUNT")
	c.ControllerIdentity = os.Getenv("CAPACITY_CONTROLLER_SERVICE_ACCOUNT")
	u, err := url.Parse(c.Audience)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || u.RawPath != "" || !serviceAccountRE.MatchString(c.CallerIdentity) || !serviceAccountRE.MatchString(c.ControllerIdentity) || c.CallerIdentity == c.ControllerIdentity {
		return c, errors.New("capacity requires exact HTTPS audience and separate caller/runtime identities")
	}
	if raw := os.Getenv("CAPACITY_EXECUTION_ENABLED"); raw != "" {
		c.AllowMutations, err = strconv.ParseBool(raw)
		if err != nil {
			return c, errors.New("invalid CAPACITY_EXECUTION_ENABLED")
		}
	}
	return c, nil
}

func LoadTarget() (Target, error) {
	var t Target
	if decode([]byte(os.Getenv("CAPACITY_TARGET_JSON")), &t) != nil {
		return t, errors.New("invalid CAPACITY_TARGET_JSON")
	}
	return t, t.Validate()
}

type TokenValidator func(context.Context, string, string) (*idtoken.Payload, error)
type Handler struct {
	Controller *Controller
	Config     HTTPConfig
	Validate   TokenValidator
}

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Path != "/reconcile" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not supported", http.StatusBadRequest)
		return
	}
	if h.Controller == nil || h.Controller.Target.Fingerprint() != h.Config.Target.Fingerprint() || h.Config.Target.Validate() != nil {
		http.Error(w, "controller unavailable", http.StatusServiceUnavailable)
		return
	}
	authorization := r.Header.Values("Authorization")
	if len(authorization) != 1 || !strings.HasPrefix(authorization[0], "Bearer ") || r.Header.Get("X-Serverless-Authorization") != "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	token := strings.TrimPrefix(authorization[0], "Bearer ")
	if token == "" || len(token) > 16384 || strings.ContainsAny(token, " \t\r\n") {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	validate := h.Validate
	if validate == nil {
		validate = idtoken.Validate
	}
	authCtx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	p, err := validate(authCtx, token, h.Config.Audience)
	cancel()
	if err != nil || p == nil || p.Audience != h.Config.Audience || (p.Issuer != "https://accounts.google.com" && p.Issuer != "accounts.google.com") || p.Subject == "" || p.Claims["email"] != h.Config.CallerIdentity || p.Claims["email_verified"] != true {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if err != nil || len(strings.TrimSpace(string(body))) > 0 {
		http.Error(w, "request body must be empty", http.StatusBadRequest)
		return
	}
	d, err := h.Controller.RunOnce(r.Context())
	if err != nil {
		http.Error(w, "capacity reconciliation unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(d)
}
