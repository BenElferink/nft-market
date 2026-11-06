package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

const rotationToken1 = "ROTATION_TOKEN_CANARY_FIRST"
const rotationToken2 = "ROTATION_TOKEN_CANARY_SECOND"

type rotationFixture struct {
	mu                       sync.Mutex
	file, mode               string
	exchanges, identities    int
	firstExpiry, secondStart time.Time
	firstLifetime            time.Duration
	cancelDuringWait         context.CancelFunc
	wrongDuration            bool
}

func (f *rotationFixture) Do(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Host != "sts.us-east-2.amazonaws.com" || r.ParseForm() != nil {
		return nil, errors.New(secretCanary)
	}
	var body string
	status := http.StatusOK
	switch r.Form.Get("Action") {
	case "AssumeRoleWithWebIdentity":
		f.exchanges++
		if r.Form.Get("DurationSeconds") != "900" {
			f.wrongDuration = true
		}
		if f.exchanges > 2 || r.Form.Get("RoleArn") != testRole || r.Header.Get("Authorization") != "" {
			return nil, errors.New(secretCanary)
		}
		expires := time.Now().Add(time.Hour)
		if f.exchanges == 1 {
			if r.Form.Get("WebIdentityToken") != rotationToken1 {
				return nil, errors.New(secretCanary)
			}
			// Short synthetic response expiry exercises the real SDK cache in a
			// local test. The request still contains the native minimum 900s.
			lifetime := f.firstLifetime
			if lifetime == 0 {
				lifetime = time.Second
			}
			f.firstExpiry = time.Now().Add(lifetime)
			expires = f.firstExpiry
		} else {
			f.secondStart = time.Now()
			if r.Form.Get("WebIdentityToken") != rotationToken2 {
				return nil, errors.New(secretCanary)
			}
		}
		provider := "arn:aws:iam::374315430813:oidc-provider/oidc.render.com/" + testWorkspace
		audience := "sts.amazonaws.com"
		subject := "workspace:" + testWorkspace + ":environment:" + testEnvironment + ":service:" + testService
		credentialNumber := f.exchanges
		if f.exchanges == 2 {
			switch f.mode {
			case "same-credentials":
				credentialNumber = 1
			case "wrong-subject":
				subject = secretCanary
			case "wrong-provider":
				provider = secretCanary
			case "wrong-audience":
				audience = secretCanary
			case "exchange-error":
				status = 400
				body = `<ErrorResponse><Error><Code>InvalidIdentityToken</Code><Message>` + secretCanary + `</Message></Error></ErrorResponse>`
			}
		}
		if body == "" {
			body = fmt.Sprintf(`<AssumeRoleWithWebIdentityResponse><AssumeRoleWithWebIdentityResult><Provider>%s</Provider><Audience>%s</Audience><SubjectFromWebIdentityToken>%s</SubjectFromWebIdentityToken><Credentials><AccessKeyId>ROTATION_ACCESS_CANARY_%d</AccessKeyId><SecretAccessKey>ROTATION_SECRET_CANARY_%d</SecretAccessKey><SessionToken>ROTATION_SESSION_CANARY_%d</SessionToken><Expiration>%s</Expiration></Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`, provider, audience, subject, credentialNumber, credentialNumber, credentialNumber, expires.UTC().Format(time.RFC3339Nano))
		}
	case "GetCallerIdentity":
		f.identities++
		if f.identities > 2 || !strings.Contains(r.Header.Get("Authorization"), fmt.Sprintf("Credential=ROTATION_ACCESS_CANARY_%d/", f.identities)) {
			return nil, errors.New(secretCanary)
		}
		if f.identities == 1 && f.mode != "unchanged-token" {
			content := rotationToken2
			if f.mode == "oversized-token" {
				content = strings.Repeat("x", maxTokenBytes+1)
			}
			// Projected token rotation may replace the inode; reads must reopen.
			if err := os.WriteFile(f.file+".new", []byte(content), 0600); err != nil {
				return nil, err
			}
			if err := os.Rename(f.file+".new", f.file); err != nil {
				return nil, err
			}
		}
		if f.identities == 1 && f.cancelDuringWait != nil {
			time.AfterFunc(100*time.Millisecond, f.cancelDuringWait)
		}
		role := "aggro-api"
		if f.identities == 2 && f.mode == "wrong-role" {
			role = "other"
		}
		body = `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>` + account + `</Account><Arn>arn:aws:sts::` + account + `:assumed-role/` + role + `/fixture</Arn><UserId>AROAFIXTURE:fixture</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>`
	default:
		return nil, errors.New(secretCanary)
	}
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"text/xml"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

func TestRotationThroughActualSDKCache(t *testing.T) {
	for _, mode := range []string{"ok", "unchanged-token", "same-credentials", "wrong-subject", "wrong-provider", "wrong-audience", "wrong-role", "exchange-error", "oversized-token"} {
		t.Run(mode, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "token")
			if err := os.WriteFile(file, []byte(rotationToken1), 0600); err != nil {
				t.Fatal(err)
			}
			fixture := &rotationFixture{file: file, mode: mode}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			out, err := checkRotation(ctx, parsed(t, "identity-rotation"), aws.Config{Region: "us-east-2", HTTPClient: fixture}, file, rotationTiming{poll: 5 * time.Millisecond, grace: 10 * time.Millisecond})
			fixture.mu.Lock()
			defer fixture.mu.Unlock()
			if fixture.wrongDuration || fixture.exchanges > 2 || fixture.identities > 2 {
				t.Fatal("native duration or call bound changed")
			}
			if mode == "ok" {
				if err != nil || !out.RotationVerified || out.Rotation == nil || !out.Rotation.TokenFileChanged || !out.Rotation.SubmittedTokenChanged || !out.Rotation.CredentialsChanged || !out.Rotation.SDKCacheReused || out.Rotation.AuthenticatedExchanges != 2 || fixture.exchanges != 2 || fixture.identities != 2 || fixture.secondStart.Before(fixture.firstExpiry.Add(10*time.Millisecond)) {
					t.Fatal("actual expiry/cache rotation proof failed", err)
				}
			} else if err == nil || out.RotationVerified || out.Rotation != nil {
				t.Fatal("incomplete rotation admitted")
			}
			if mode == "unchanged-token" && (fixture.exchanges != 1 || fixture.identities != 1 || safeFailureMessage(err) != "runtimecheck_rotation_timeout_token_unchanged") {
				t.Fatal("unchanged token caused forced refresh or lost bound")
			}
			encoded, _ := json.Marshal(out)
			printed := string(encoded) + safeFailureMessage(err)
			if err != nil {
				printed += err.Error()
			}
			if strings.Contains(printed, "CANARY") || strings.Contains(printed, secretCanary) || strings.Contains(printed, file) {
				t.Fatal("sensitive receipt or diagnostic")
			}
		})
	}
}

func TestRotationWaitDiagnosticsThroughSDK(t *testing.T) {
	for _, tc := range []struct {
		name, mode, want string
		cancel           bool
	}{
		{"unchanged-before-expiry", "unchanged-token", "runtimecheck_rotation_timeout_token_unchanged_and_expiry_not_crossed", false},
		{"changed-before-expiry", "ok", "runtimecheck_rotation_timeout_expiry_not_crossed", false},
		{"canceled-during-wait", "unchanged-token", "runtimecheck_rotation_canceled", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "PRIVATE_TOKEN_PATH_CANARY")
			if err := os.WriteFile(file, []byte(rotationToken1), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			fixture := &rotationFixture{file: file, mode: tc.mode, firstLifetime: time.Hour}
			if tc.cancel {
				fixture.cancelDuringWait = cancel
			}
			out, err := checkRotation(ctx, parsed(t, "identity-rotation"), aws.Config{Region: "us-east-2", HTTPClient: fixture}, file, rotationTiming{poll: 5 * time.Millisecond, grace: 10 * time.Millisecond})
			fixture.mu.Lock()
			defer fixture.mu.Unlock()
			if safeFailureMessage(err) != tc.want || fixture.exchanges != 1 || fixture.identities != 1 || fixture.wrongDuration || out.RotationVerified || out.Rotation != nil {
				t.Fatalf("wait diagnostic or exchange bound: got %s, exchanges %d, identities %d", safeFailureMessage(err), fixture.exchanges, fixture.identities)
			}
			encoded, _ := json.Marshal(out)
			if strings.Contains(string(encoded)+safeFailureMessage(err), "CANARY") {
				t.Fatal("sensitive diagnostic output")
			}
		})
	}
}

func TestRotationWaitTimeoutObservationBoundaries(t *testing.T) {
	now := time.Now()
	first := rotationExchange{receivedAt: now.Add(-time.Minute), expires: now.Add(-time.Second)}
	for _, tc := range []struct {
		name              string
		observed, changed bool
		want              string
	}{
		{"before-first-read", false, false, "runtimecheck_rotation_timeout_token_unobserved"},
		{"expired-between-polls", true, true, "runtimecheck_rotation_timeout_before_refresh"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := safeFailureMessage(rotationWaitFailure(context.DeadlineExceeded, first, now, 0, tc.observed, tc.changed)); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

func TestRotationWaitDoesNotKeepAStaleChangedObservation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(rotationToken2), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	first := rotationExchange{receivedAt: now, expires: now.Add(time.Hour), token: sha256.Sum256([]byte(rotationToken1))}
	r := &rotationObservation{timing: rotationTiming{poll: time.Millisecond}, attempts: 1, exchanges: []rotationExchange{first}}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	reverted := make(chan error, 1)
	time.AfterFunc(100*time.Millisecond, func() {
		if err := os.WriteFile(file+".new", []byte(rotationToken1), 0600); err != nil {
			reverted <- err
			return
		}
		reverted <- os.Rename(file+".new", file)
	})
	err := waitForRotation(ctx, r, file)
	if writeErr := <-reverted; writeErr != nil {
		t.Fatal(writeErr)
	}
	if got := safeFailureMessage(err); got != "runtimecheck_rotation_timeout_token_unchanged_and_expiry_not_crossed" {
		t.Fatalf("stale changed observation retained: %s", got)
	}
	_, attempts, changed := r.snapshot()
	if attempts != 1 || changed {
		t.Fatal("diagnostic observation admitted a rotation")
	}
}

func TestRotationCancellationMakesNoCalls(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fixture := &rotationFixture{}
	out, err := checkRotation(ctx, parsed(t, "identity-rotation"), aws.Config{Region: "us-east-2", HTTPClient: fixture}, "unused", nativeRotationTiming)
	if safeFailureMessage(err) != "runtimecheck_caller_identity_canceled" || out.RotationVerified || fixture.exchanges != 0 || fixture.identities != 0 {
		t.Fatal("canceled probe made requests or produced proof")
	}
}

func TestRotationModeCannotAlterProofBoundsOrUseObjects(t *testing.T) {
	for _, extra := range [][]string{{"--scope", "media"}, {"--duration-seconds", "1"}, {"--timeout", "1"}, {"--poll", "1"}} {
		e := testEnv()
		if _, err := parse(append(args("identity-rotation"), extra...), func(k string) string { return e[k] }); err == nil {
			t.Fatal("rotation admitted an unbounded or overridden option")
		}
	}
	if rotationCredentialDuration != 900*time.Second || rotationDeadline != 20*time.Minute || maximumRotationDeadline != 75*time.Minute || nativeRotationTiming.poll != 15*time.Second || nativeRotationTiming.grace != 2*time.Second {
		t.Fatal("native acceptance bounds changed")
	}
}

func TestRotationTimeoutOptionBoundsAndMode(t *testing.T) {
	if got := parsed(t, "identity-rotation").RotationTimeout; got != 20*time.Minute {
		t.Fatalf("default changed: %s", got)
	}
	e := testEnv()
	for _, tc := range []struct {
		value string
		want  time.Duration
	}{
		{"20m", 20 * time.Minute},
		{"70m", 70 * time.Minute},
		{"75m", 75 * time.Minute},
	} {
		o, err := parse(append(args("identity-rotation"), "--rotation-timeout", tc.value), func(k string) string { return e[k] })
		if err != nil || o.RotationTimeout != tc.want {
			t.Fatalf("bounded timeout rejected: %s", tc.value)
		}
	}
	for _, value := range []string{"0", "-20m", "19m59s", "75m1ns", "24h", "999999999999999999h", secretCanary} {
		if _, err := parse(append(args("identity-rotation"), "--rotation-timeout", value), func(k string) string { return e[k] }); err == nil {
			t.Fatal("invalid or unbounded rotation timeout admitted")
		}
	}
	for _, mode := range []string{"identity", "object-roundtrip"} {
		a := args(mode)
		if mode == "object-roundtrip" {
			a = append(a, "--scope", "media")
		}
		// Explicit default is also forbidden outside the rotation mode.
		for _, value := range []string{"20m", "70m"} {
			if _, err := parse(append(a, "--rotation-timeout", value), func(k string) string { return e[k] }); err == nil {
				t.Fatal("rotation timeout admitted in another mode")
			}
		}
	}
}

func TestRotationExtendedBudgetPreservesSDKExpiryProof(t *testing.T) {
	file := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(file, []byte(rotationToken1), 0600); err != nil {
		t.Fatal(err)
	}
	e := testEnv()
	o, err := parse(append(args("identity-rotation"), "--rotation-timeout", "70m"), func(k string) string { return e[k] })
	if err != nil {
		t.Fatal(err)
	}
	fixture := &rotationFixture{file: file, mode: "ok"}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := checkRotation(ctx, o, aws.Config{Region: "us-east-2", HTTPClient: fixture}, file, rotationTiming{poll: 5 * time.Millisecond, grace: 10 * time.Millisecond})
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if err != nil || !out.RotationVerified || out.Rotation == nil || !out.Rotation.SDKCacheReused || !out.Rotation.SubmittedTokenChanged || fixture.exchanges != 2 || fixture.identities != 2 || fixture.wrongDuration || fixture.secondStart.Before(fixture.firstExpiry.Add(10*time.Millisecond)) {
		t.Fatal("extended wait budget changed expiry/cache proof", err)
	}
}

func TestRotationRejectsInvalidTimeoutBeforeRequests(t *testing.T) {
	for _, timeout := range []time.Duration{0, 19 * time.Minute, 76 * time.Minute} {
		o := parsed(t, "identity-rotation")
		o.RotationTimeout = timeout
		fixture := &rotationFixture{}
		out, err := checkRotation(context.Background(), o, aws.Config{Region: "us-east-2", HTTPClient: fixture}, "unused", nativeRotationTiming)
		if safeFailureMessage(err) != "runtimecheck_arguments_invalid" || out.RotationVerified || fixture.exchanges != 0 || fixture.identities != 0 {
			t.Fatal("invalid direct timeout made requests")
		}
	}
}

func TestBoundedTokenReadsRejectInvalidFiles(t *testing.T) {
	for _, kind := range []string{"empty", "oversized", "directory", "fifo", "missing", "valid-symlink"} {
		t.Run(kind, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "token")
			switch kind {
			case "empty", "oversized":
				size := 0
				if kind == "oversized" {
					size = maxTokenBytes + 1
				}
				if err := os.WriteFile(file, []byte(strings.Repeat("x", size)), 0600); err != nil {
					t.Fatal(err)
				}
			case "directory":
				if err := os.Mkdir(file, 0700); err != nil {
					t.Fatal(err)
				}
			case "fifo":
				if err := syscall.Mkfifo(file, 0600); err != nil {
					t.Fatal(err)
				}
			case "valid-symlink":
				if err := os.WriteFile(file+".real", []byte(rotationToken1), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(file+".real", file); err != nil {
					t.Fatal(err)
				}
			}
			token, err := diagnosticTokenFile(file).GetIdentityToken()
			if kind == "valid-symlink" {
				if err != nil || string(token) != rotationToken1 {
					t.Fatal("projected symlink rejected")
				}
			} else if err == nil || token != nil || strings.Contains(safeFailureMessage(err), file) {
				t.Fatal("unbounded token file accepted or path leaked")
			}
		})
	}
}

func TestRotationCannotForceAnEarlyOrThirdExchange(t *testing.T) {
	first := rotationExchange{receivedAt: time.Now(), expires: time.Now().Add(time.Minute)}
	r := &rotationObservation{timing: nativeRotationTiming, attempts: 1, exchanges: []rotationExchange{first}, fileChanged: true}
	in := &sts.AssumeRoleWithWebIdentityInput{DurationSeconds: aws.Int32(900), WebIdentityToken: aws.String(rotationToken2)}
	if safeFailureMessage(r.begin(in)) != "runtimecheck_rotation_premature_refresh" || r.attempts != 1 {
		t.Fatal("early cache refresh was allowed")
	}
	r.attempts = 2
	if safeFailureMessage(r.begin(in)) != "runtimecheck_rotation_exchange_bound_refused" {
		t.Fatal("third exchange admitted")
	}
}

func TestExpiryRequiresBothWallAndMonotonicThresholds(t *testing.T) {
	deadline := time.Date(2026, 10, 31, 12, 15, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		wall    time.Time
		elapsed time.Duration
		want    bool
	}{
		{"wall-jumped-forward", deadline.Add(time.Hour), time.Minute, false},
		{"wall-jumped-back", deadline.Add(-time.Minute), 16 * time.Minute, false},
		{"exact-both-thresholds", deadline, 15 * time.Minute, true},
		{"both-passed", deadline.Add(time.Minute), 16 * time.Minute, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := expiryThresholdPassed(deadline, tc.wall, 15*time.Minute, tc.elapsed); got != tc.want {
				t.Fatal("expiry proof used only one clock")
			}
		})
	}
}

func TestRotationRejectsSubmittedTokenRevertingAfterFileObservation(t *testing.T) {
	now := time.Now()
	first := rotationExchange{receivedAt: now.Add(-time.Minute), expires: now.Add(-time.Second), token: sha256.Sum256([]byte(rotationToken1))}
	r := &rotationObservation{attempts: 1, exchanges: []rotationExchange{first}, fileChanged: true}
	err := r.begin(&sts.AssumeRoleWithWebIdentityInput{DurationSeconds: aws.Int32(900), WebIdentityToken: aws.String(rotationToken1)})
	if safeFailureMessage(err) != "runtimecheck_rotation_submitted_token_unchanged" || r.attempts != 1 {
		t.Fatal("file observation substituted for the actual submitted token")
	}
}
