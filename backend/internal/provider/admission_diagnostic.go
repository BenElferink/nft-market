package provider

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// Admission diagnostics describe explicit rejection wording, not an inferred
// provider cap. Never retain provider text, URLs, credentials or header values in
// an error: only these fixed categories and a bounded integer may leave here.
type admissionFailure struct {
	category   string
	retryAfter int
}

func (e admissionFailure) Error() string {
	return fmt.Sprintf("%s (admission=%s retry_after_seconds=%d)", HTTPError{http.StatusTooManyRequests}, e.category, e.retryAfter)
}

// Preserve callers' existing typed status checks and admission retry policy.
func (e admissionFailure) Unwrap() error { return HTTPError{http.StatusTooManyRequests} }

func ogmiosAdmissionFailure(response *http.Response) error {
	category := "unspecified"
	if response.Body != nil {
		// websocket.Dial has already closed the transport and buffered at most
		// 1024 bytes, discarding transport read errors. Only classify a known
		// complete body: a truncated or unknown-length prefix could omit a
		// later negation or conflicting reason. Retain our own read bound too.
		raw, err := io.ReadAll(io.LimitReader(response.Body, 1024))
		response.Body.Close()
		if err == nil && len(raw) < 1024 && response.ContentLength >= 0 && response.ContentLength == int64(len(raw)) {
			category = admissionWording(string(raw))
		}
	}

	retryAfter := 0
	values := response.Header.Values("Retry-After")
	if len(values) == 1 && len(values[0]) > 0 && len(values[0]) <= 4 {
		digits := true
		for _, ch := range values[0] {
			if ch < '0' || ch > '9' {
				digits = false
				break
			}
		}
		if digits {
			if seconds, err := strconv.Atoi(values[0]); err == nil && seconds <= 3600 {
				retryAfter = seconds
			}
		}
	}
	// This value is diagnostic only; Connect retains its fixed shared cooldown.
	return admissionFailure{category: category, retryAfter: retryAfter}
}

func admissionWording(raw string) string {
	// Token boundaries prevent substring guesses such as "corporate"=>"rate".
	// Restrict normalization to ASCII words. Unknown formats remain unspecified.
	text := strings.ReplaceAll(strings.ToLower(raw), "’", "'")
	text = strings.ReplaceAll(text, "n't", " not")
	words := strings.FieldsFunc(text, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	for _, word := range words {
		switch word {
		case "no", "not", "never", "none", "without", "neither", "false", "cannot", "under", "below", "previously", "if", "whether", "maybe", "might", "would":
			return "unspecified"
		}
	}
	body := " " + strings.Join(words, " ") + " "
	category, matches := "unspecified", 0
	for _, reason := range []struct {
		category string
		phrases  []string
	}{
		{"connection-limit", []string{"too many connections", "connection limit exceeded", "connection limit reached", "connections limit exceeded", "connections limit reached", "maximum number of connections reached", "maximum number of connections exceeded"}},
		{"rate-limit", []string{"rate limit exceeded", "rate limit reached", "rate limit exhausted"}},
		{"quota-limit", []string{"quota exceeded", "quota exhausted", "quota limit exceeded", "quota limit reached", "quota limit exhausted"}},
	} {
		for _, phrase := range reason.phrases {
			if strings.Contains(body, " "+phrase+" ") {
				category = reason.category
				matches++
				break
			}
		}
	}
	if matches != 1 {
		return "unspecified"
	}
	return category
}
