package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

const (
	rotationDeadline           = 20 * time.Minute
	maximumRotationDeadline    = 75 * time.Minute
	rotationCredentialDuration = 15 * time.Minute
	maxTokenBytes              = 64 * 1024
)

type rotationTiming struct{ poll, grace time.Duration }

var nativeRotationTiming = rotationTiming{poll: 15 * time.Second, grace: 2 * time.Second}

func validRotationTimeout(timeout time.Duration) bool {
	return timeout >= rotationDeadline && timeout <= maximumRotationDeadline
}

// No token, credential, fingerprint or session identifier is serializable.
type rotationEvidence struct {
	TokenFileChanged       bool      `json:"tokenFileChanged"`
	SubmittedTokenChanged  bool      `json:"submittedTokenChanged"`
	CredentialsChanged     bool      `json:"credentialsChanged"`
	SDKCacheReused         bool      `json:"sdkCacheReused"`
	AuthenticatedExchanges int       `json:"authenticatedExchanges"`
	FirstExpiresAt         time.Time `json:"firstExpiresAt"`
	SecondExpiresAt        time.Time `json:"secondExpiresAt"`
	ElapsedMilliseconds    int64     `json:"elapsedMilliseconds"`
}

type rotationExchange struct {
	receivedAt, expires time.Time
	token, credentials  [32]byte
}

type rotationObservation struct {
	mu          sync.Mutex
	timing      rotationTiming
	attempts    int
	exchanges   []rotationExchange
	fileChanged bool
}

func credentialFingerprint(access, secret, session string) [32]byte {
	// A fixed string array is unambiguous even if a synthetic value contains NUL.
	encoded, _ := json.Marshal([3]string{access, secret, session})
	return sha256.Sum256(encoded)
}

// Both wall time and elapsed monotonic time must cross the actual STS expiry.
// The receivedAt value comes from time.Now and retains its monotonic component.
func expiryPassed(first rotationExchange, now time.Time, grace time.Duration) bool {
	return expiryThresholdPassed(first.expires.Add(grace), now, first.expires.Sub(first.receivedAt)+grace, now.Sub(first.receivedAt))
}

func expiryThresholdPassed(wallDeadline, wallNow time.Time, requiredElapsed, elapsed time.Duration) bool {
	return !wallNow.Before(wallDeadline) && elapsed >= requiredElapsed
}

func (r *rotationObservation) begin(in *sts.AssumeRoleWithWebIdentityInput) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if aws.ToInt32(in.DurationSeconds) != 900 || len(aws.ToString(in.WebIdentityToken)) == 0 || len(aws.ToString(in.WebIdentityToken)) > maxTokenBytes || r.attempts >= 2 {
		return diagnostic(stageRotation, "exchange_bound_refused")
	}
	if r.attempts == 1 {
		if len(r.exchanges) != 1 || !r.fileChanged || !expiryPassed(r.exchanges[0], time.Now(), r.timing.grace) {
			return diagnostic(stageRotation, "premature_refresh")
		}
		if sha256.Sum256([]byte(aws.ToString(in.WebIdentityToken))) == r.exchanges[0].token {
			return diagnostic(stageRotation, "submitted_token_unchanged")
		}
	}
	r.attempts++
	return nil
}

func (r *rotationObservation) accept(in *sts.AssumeRoleWithWebIdentityInput, out *sts.AssumeRoleWithWebIdentityOutput) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	got := rotationExchange{
		receivedAt: time.Now(), expires: aws.ToTime(out.Credentials.Expiration),
		token:       sha256.Sum256([]byte(aws.ToString(in.WebIdentityToken))),
		credentials: credentialFingerprint(aws.ToString(out.Credentials.AccessKeyId), aws.ToString(out.Credentials.SecretAccessKey), aws.ToString(out.Credentials.SessionToken)),
	}
	if r.attempts != len(r.exchanges)+1 || len(r.exchanges) >= 2 {
		return diagnostic(stageRotation, "exchange_bound_refused")
	}
	if len(r.exchanges) == 1 {
		first := r.exchanges[0]
		if got.credentials == first.credentials || !got.expires.After(first.expires) {
			return diagnostic(stageRotation, "credentials_unchanged")
		}
	}
	r.exchanges = append(r.exchanges, got)
	return nil
}

func (r *rotationObservation) snapshot() ([]rotationExchange, int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]rotationExchange(nil), r.exchanges...), r.attempts, r.fileChanged
}

func readBoundedToken(path string) ([]byte, error) {
	// Nonblocking open also refuses a replaced FIFO/device without hanging the
	// bounded job before its regular-file check. Projected-file symlinks work.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > maxTokenBytes {
		return nil, diagnostic(stageExchange, "token_file_invalid_size_or_type")
	}
	token, err := io.ReadAll(io.LimitReader(f, maxTokenBytes+1))
	if err != nil {
		return nil, err
	}
	if len(token) == 0 || len(token) > maxTokenBytes {
		return nil, diagnostic(stageExchange, "token_file_invalid_size_or_type")
	}
	return token, nil
}

func waitForRotation(ctx context.Context, r *rotationObservation, tokenFile string) error {
	exchanges, attempts, _ := r.snapshot()
	if len(exchanges) != 1 || attempts != 1 {
		return diagnostic(stageRotation, "initial_exchange_unproven")
	}
	first := exchanges[0]
	// Keep the last successful read, not a sticky "ever changed" bit: a
	// projected token can revert between polls. These are diagnostic observations
	// only; admission still requires a changed read after real expiry below.
	observed, changed := false, false
	waitFailure := func(err error) error {
		return rotationWaitFailure(err, first, time.Now(), r.timing.grace, observed, changed)
	}
	for {
		if err := ctx.Err(); err != nil {
			return waitFailure(err)
		}
		token, err := diagnosticTokenFile(tokenFile).GetIdentityToken()
		if err != nil {
			return err
		}
		observed, changed = true, sha256.Sum256(token) != first.token
		if changed && expiryPassed(first, time.Now(), r.timing.grace) {
			r.mu.Lock()
			r.fileChanged = true
			r.mu.Unlock()
			return nil
		}
		timer := time.NewTimer(r.timing.poll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return waitFailure(ctx.Err())
		case <-timer.C:
		}
	}
}

// Timeout labels describe the last successful file read and the actual expiry
// threshold at exit. They do not infer provider rotation cadence or file state
// between polls, and contain no externally supplied text or sensitive values.
func rotationWaitFailure(err error, first rotationExchange, now time.Time, grace time.Duration, observed, changed bool) error {
	if !errors.Is(err, context.DeadlineExceeded) {
		return classifyFailure(stageRotation, err)
	}
	if !observed {
		return diagnostic(stageRotation, "timeout_token_unobserved")
	}
	if !expiryPassed(first, now, grace) {
		if !changed {
			return diagnostic(stageRotation, "timeout_token_unchanged_and_expiry_not_crossed")
		}
		return diagnostic(stageRotation, "timeout_expiry_not_crossed")
	}
	if !changed {
		return diagnostic(stageRotation, "timeout_token_unchanged")
	}
	// Expiry may cross while the final poll timer is pending. A changed read
	// before expiry does not permit an exchange after the deadline.
	return diagnostic(stageRotation, "timeout_before_refresh")
}

func checkRotation(ctx context.Context, o options, base aws.Config, tokenFile string, timing rotationTiming) (result, error) {
	if o.Mode != "identity-rotation" || o.Scope != "" || !validRotationTimeout(o.RotationTimeout) {
		return result{}, diagnostic(stageArguments, "invalid")
	}
	// These timing seams shorten synthetic local fixtures only. The native
	// entrypoint bounds the total to 20-75m, fixes 15s/2s polling/grace, and
	// the provider always requests 900 seconds. A parent deadline still wins.
	ctx, cancel := context.WithTimeout(ctx, o.RotationTimeout)
	defer cancel()
	started := time.Now()
	observation := &rotationObservation{timing: timing}
	cfg, representation := credentialConfig(base, o, tokenFile, observation)
	client := sts.NewFromConfig(cfg)
	identity := func() (result, error) {
		operation, stop := context.WithTimeout(ctx, 30*time.Second)
		defer stop()
		return check(operation, o, client, nil)
	}
	if _, err := identity(); err != nil {
		return result{}, err
	}
	first, attempts, _ := observation.snapshot()
	if len(first) != 1 || attempts != 1 {
		return result{}, diagnostic(stageRotation, "initial_exchange_unproven")
	}
	// This must be a cache hit. No new cache, invalidation or expiry adjustment.
	operation, stop := context.WithTimeout(ctx, 30*time.Second)
	cached, err := cfg.Credentials.Retrieve(operation)
	stop()
	if err != nil {
		return result{}, classifyFailure(stageRotation, err)
	}
	_, attempts, _ = observation.snapshot()
	if attempts != 1 || !cached.CanExpire || !cached.Expires.Equal(first[0].expires) || credentialFingerprint(cached.AccessKeyID, cached.SecretAccessKey, cached.SessionToken) != first[0].credentials {
		return result{}, diagnostic(stageRotation, "initial_cache_unproven")
	}
	if err := waitForRotation(ctx, observation, tokenFile); err != nil {
		return result{}, err
	}
	out, err := identity()
	if err != nil {
		return result{}, err
	}
	exchanges, attempts, changed := observation.snapshot()
	if len(exchanges) != 2 || attempts != 2 || !changed || exchanges[0].token == exchanges[1].token || !expiryPassed(exchanges[0], exchanges[1].receivedAt, timing.grace) {
		return result{}, diagnostic(stageRotation, "refresh_unproven")
	}
	out.ProviderRepresentation = aws.ToString(representation.Load())
	out.RotationVerified = true
	out.Rotation = &rotationEvidence{
		TokenFileChanged: true, SubmittedTokenChanged: true, CredentialsChanged: true, SDKCacheReused: true,
		AuthenticatedExchanges: 2, FirstExpiresAt: exchanges[0].expires.UTC(), SecondExpiresAt: exchanges[1].expires.UTC(),
		ElapsedMilliseconds: time.Since(started).Milliseconds(),
	}
	return out, nil
}
