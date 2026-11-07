package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/aws-sdk-go-v2/service/sts/types"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
)

type exchangeFunc func(context.Context, *sts.AssumeRoleWithWebIdentityInput) (*sts.AssumeRoleWithWebIdentityOutput, error)

func (f exchangeFunc) AssumeRoleWithWebIdentity(ctx context.Context, in *sts.AssumeRoleWithWebIdentityInput, _ ...func(*sts.Options)) (*sts.AssumeRoleWithWebIdentityOutput, error) {
	return f(ctx, in)
}

func TestAuthenticatedSubjectCheckedBeforeCredentialCache(t *testing.T) {
	for _, providerForm := range []string{"https_issuer", "iam_oidc_provider_arn"} {
		t.Run(providerForm, func(t *testing.T) {
			for _, kind := range []string{"ok", "wrong-workspace", "wrong-environment", "wrong-service", "wrong-audience", "missing-audience", "missing-subject", "missing-provider", "provider-without-scheme", "provider-suffix", "nil", "nil-credentials", "expired", "error"} {
				t.Run(kind, func(t *testing.T) {
					o := parsed(t, "identity")
					file := filepath.Join(t.TempDir(), "token")
					if err := os.WriteFile(file, []byte("synthetic-jwt-not-trusted-locally"), 0600); err != nil {
						t.Fatal(err)
					}
					calls := 0
					client := exchangeFunc(func(context.Context, *sts.AssumeRoleWithWebIdentityInput) (*sts.AssumeRoleWithWebIdentityOutput, error) {
						calls++
						out := &sts.AssumeRoleWithWebIdentityOutput{Provider: aws.String("https://oidc.render.com/" + testWorkspace), Audience: aws.String("sts.amazonaws.com"), SubjectFromWebIdentityToken: aws.String("workspace:" + testWorkspace + ":environment:" + testEnvironment + ":service:" + testService), Credentials: &types.Credentials{AccessKeyId: aws.String("synthetic-secret-access"), SecretAccessKey: aws.String("synthetic-secret-key"), SessionToken: aws.String("synthetic-secret-token"), Expiration: aws.Time(time.Now().Add(time.Hour))}}
						if providerForm == "iam_oidc_provider_arn" {
							out.Provider = aws.String("arn:aws:iam::374315430813:oidc-provider/oidc.render.com/" + testWorkspace)
						}
						switch kind {
						case "wrong-workspace":
							out.SubjectFromWebIdentityToken = aws.String(strings.Replace(aws.ToString(out.SubjectFromWebIdentityToken), testWorkspace, "tea-11111111111111111111", 1))
						case "wrong-environment":
							out.SubjectFromWebIdentityToken = aws.String(strings.Replace(aws.ToString(out.SubjectFromWebIdentityToken), testEnvironment, "default", 1))
						case "wrong-service":
							out.SubjectFromWebIdentityToken = aws.String(strings.Replace(aws.ToString(out.SubjectFromWebIdentityToken), testService, "srv-11111111111111111111", 1))
						case "wrong-audience":
							out.Audience = aws.String("other")
						case "missing-audience":
							out.Audience = nil
						case "missing-subject":
							out.SubjectFromWebIdentityToken = nil
						case "missing-provider":
							out.Provider = nil
						case "provider-without-scheme":
							out.Provider = aws.String("oidc.render.com/" + testWorkspace)
						case "provider-suffix":
							out.Provider = aws.String("https://oidc.render.com/" + testWorkspace + "/")
						case "nil":
							return nil, nil
						case "nil-credentials":
							out.Credentials = nil
						case "expired":
							out.Credentials.Expiration = aws.Time(time.Now().Add(-time.Minute))
						case "error":
							return nil, errors.New("synthetic-secret-canary")
						}
						return out, nil
					})
					cache := aws.NewCredentialsCache(stscreds.NewWebIdentityRoleProvider(verifiedExchange{client: client, expected: o}, o.RoleARN, stscreds.IdentityTokenFile(file)))
					for attempt := 0; attempt < 2; attempt++ {
						creds, err := cache.Retrieve(context.Background())
						if kind == "ok" {
							if err != nil || creds.AccessKeyID == "" {
								t.Fatal("authenticated exchange refused", err)
							}
						} else if err == nil || creds.AccessKeyID != "" || strings.Contains(err.Error(), "synthetic-secret") {
							t.Fatal("wrong-subject credentials escaped or error leaked")
						}
					}
					want := 2
					if kind == "ok" {
						want = 1
					}
					if calls != want {
						t.Fatal("credential cache admission differs", calls)
					}
				})
			}
		})
	}
}

type fakeHTTP func(*http.Request) (*http.Response, error)

func (f fakeHTTP) Do(r *http.Request) (*http.Response, error) { return f(r) }

func TestExactProviderRepresentationsThroughSDKCache(t *testing.T) {
	const issuer = "https://oidc.render.com/" + testWorkspace
	const providerARN = "arn:aws:iam::374315430813:oidc-provider/oidc.render.com/" + testWorkspace
	for _, tc := range []struct{ name, provider, representation string }{
		{"issuer", issuer, "https_issuer"},
		{"registered-provider", providerARN, "iam_oidc_provider_arn"},
		{"wrong-account", strings.Replace(providerARN, account, "111111111111", 1), ""},
		{"wrong-workspace", strings.Replace(providerARN, testWorkspace, "tea-11111111111111111111", 1), ""},
		{"wrong-issuer-workspace", strings.Replace(issuer, testWorkspace, "tea-11111111111111111111", 1), ""},
		{"wrong-partition", strings.Replace(providerARN, "arn:aws:", "arn:aws-us-gov:", 1), ""},
		{"wrong-path", strings.Replace(providerARN, "/oidc.render.com/", "/other/oidc.render.com/", 1), ""},
		{"arn-trailing-slash", providerARN + "/", ""},
		{"issuer-trailing-slash", issuer + "/", ""},
		{"arn-suffix", providerARN + ":suffix", ""},
		{"arn-extra-path", providerARN + "/extra", ""},
		{"bare-host", strings.TrimPrefix(issuer, "https://"), ""},
		{"issuer-port", strings.Replace(issuer, "oidc.render.com", "oidc.render.com:443", 1), ""},
		{"arn-wildcard", strings.Replace(providerARN, testWorkspace, "*", 1), ""},
		{"missing", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "token")
			if err := os.WriteFile(file, []byte("synthetic-token"), 0600); err != nil {
				t.Fatal(err)
			}
			calls := 0
			transport := fakeHTTP(func(r *http.Request) (*http.Response, error) {
				calls++
				body := `<AssumeRoleWithWebIdentityResponse><AssumeRoleWithWebIdentityResult><Provider>` + tc.provider + `</Provider><Audience>sts.amazonaws.com</Audience><SubjectFromWebIdentityToken>workspace:` + testWorkspace + `:environment:` + testEnvironment + `:service:` + testService + `</SubjectFromWebIdentityToken><Credentials><AccessKeyId>synthetic</AccessKeyId><SecretAccessKey>synthetic</SecretAccessKey><SessionToken>synthetic</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/xml"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			cfg, observed := oneAttemptConfig(aws.Config{Region: "us-east-2", HTTPClient: transport}, parsed(t, "identity"), file)
			for i := 0; i < 2; i++ {
				credentials, err := cfg.Credentials.Retrieve(context.Background())
				if tc.representation == "" {
					if err == nil || safeFailureMessage(err) != "runtimecheck_exchange_issuer_mismatch" || credentials.AccessKeyID != "" || observed.Load() != nil {
						t.Fatal("unapproved provider admitted or reported")
					}
				} else if err != nil || credentials.AccessKeyID != "synthetic" || aws.ToString(observed.Load()) != tc.representation {
					t.Fatal("documented provider representation refused", err)
				}
			}
			wantCalls := 2
			if tc.representation != "" {
				wantCalls = 1
			}
			if calls != wantCalls {
				t.Fatal("provider validation did not precede cache admission", calls)
			}
		})
	}
}

func TestSDKCredentialExchangeAndOperationsDoNotRetry(t *testing.T) {
	for _, stage := range []string{"exchange", "identity", "object"} {
		t.Run(stage, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "token")
			if err := os.WriteFile(file, []byte("synthetic-oidc"), 0600); err != nil {
				t.Fatal(err)
			}
			calls := map[string]int{}
			transport := fakeHTTP(func(r *http.Request) (*http.Response, error) {
				operation := "object"
				if r.URL.Host == "sts.us-east-2.amazonaws.com" {
					if err := r.ParseForm(); err != nil {
						t.Fatal(err)
					}
					operation = "identity"
					if r.Form.Get("Action") == "AssumeRoleWithWebIdentity" {
						operation = "exchange"
						if r.Form.Get("RoleArn") != testRole || r.Form.Get("WebIdentityToken") != "synthetic-oidc" || r.Header.Get("Authorization") != "" {
							t.Fatal("credential exchange lost exact web identity")
						}
					}
				} else if r.URL.Host != "aggro-fixture-bucket.s3.us-east-2.amazonaws.com" {
					t.Fatal("unexpected endpoint")
				}
				calls[operation]++
				status, body := 500, `<ErrorResponse><Error><Code>InternalFailure</Code><Message>synthetic-secret-canary</Message></Error></ErrorResponse>`
				if operation == "exchange" && stage != "exchange" {
					status = 200
					body = `<AssumeRoleWithWebIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleWithWebIdentityResult><Provider>https://oidc.render.com/tea-01234567890123456789</Provider><Audience>sts.amazonaws.com</Audience><SubjectFromWebIdentityToken>workspace:tea-01234567890123456789:environment:evm-01234567890123456789:service:srv-01234567890123456789</SubjectFromWebIdentityToken><Credentials><AccessKeyId>synthetic-access</AccessKeyId><SecretAccessKey>synthetic-secret</SecretAccessKey><SessionToken>synthetic-session</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials><AssumedRoleUser><Arn>arn:aws:sts::374315430813:assumed-role/aggro-api/synthetic</Arn><AssumedRoleId>synthetic:session</AssumedRoleId></AssumedRoleUser></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{"text/xml"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			cfg, _ := oneAttemptConfig(aws.Config{Region: "us-east-2", HTTPClient: transport}, parsed(t, "identity"), file)
			var err error
			if stage == "object" {
				_, err = s3.NewFromConfig(cfg).PutObject(context.Background(), &s3.PutObjectInput{Bucket: aws.String("aggro-fixture-bucket"), Key: aws.String("cardano/" + qualificationKey), Body: strings.NewReader(payload)})
			} else {
				_, err = sts.NewFromConfig(cfg).GetCallerIdentity(context.Background(), &sts.GetCallerIdentityInput{})
			}
			if err == nil || calls[stage] != 1 || calls["exchange"] != 1 {
				t.Fatal("SDK retry bound failed", calls)
			}
		})
	}
}

const testRole = "arn:aws:iam::374315430813:role/aggro-api"
const testWorkspace = "tea-01234567890123456789"
const testEnvironment = "evm-01234567890123456789"
const testService = "srv-01234567890123456789"

func testEnv() map[string]string {
	return map[string]string{"RUNTIME_PLATFORM": "render", "MARKET_IS_LIVE": "false", "RENDER_SERVICE_ID": testService, "AWS_ROLE_ARN": testRole, "MEDIA_BUCKET": "aggro-fixture-bucket", "EVIDENCE_ARCHIVE_BUCKET": "aggro-fixture-bucket", "EVIDENCE_ARCHIVE_PREFIX": "evidence/", "BACKUP_BUCKET": "aggro-fixture-bucket", "BACKUP_PREFIX": "database/"}
}
func args(mode string) []string {
	return []string{"--mode", mode, "--account", account, "--role-arn", testRole, "--service-id", testService, "--workspace-id", testWorkspace, "--environment-id", testEnvironment}
}
func parsed(t *testing.T, mode string) options {
	t.Helper()
	a := args(mode)
	if mode == "object-roundtrip" {
		a = append(a, "--scope", "media")
	}
	e := testEnv()
	o, err := parse(a, func(k string) string { return e[k] })
	if err != nil {
		t.Fatal(err)
	}
	return o
}

type identityFunc func(context.Context) (*sts.GetCallerIdentityOutput, error)

func (f identityFunc) GetCallerIdentity(ctx context.Context, _ *sts.GetCallerIdentityInput, _ ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error) {
	return f(ctx)
}
func goodIdentity(context.Context) (*sts.GetCallerIdentityOutput, error) {
	return &sts.GetCallerIdentityOutput{Account: aws.String(account), Arn: aws.String("arn:aws:sts::374315430813:assumed-role/aggro-api/synthetic"), UserId: aws.String("AROASYNTHETIC:synthetic")}, nil
}
func TestExactIdentityAndSafeScope(t *testing.T) {
	for _, scope := range []string{"media", "evidence", "backup"} {
		e := testEnv()
		o, err := parse(append(args("object-roundtrip"), "--scope", scope), func(k string) string { return e[k] })
		if err != nil || o.Prefix == "" {
			t.Fatal(scope, err)
		}
	}
	for _, tc := range []struct{ key, value string }{{"RENDER_SERVICE_ID", "srv-other"}, {"AWS_ROLE_ARN", testRole + "-other"}, {"MARKET_IS_LIVE", "true"}, {"RUNTIME_PLATFORM", ""}, {"MEDIA_BUCKET", "bad/bucket"}, {"EVIDENCE_ARCHIVE_PREFIX", "evidence/../private/"}, {"BACKUP_PREFIX", "database/nested/"}} {
		t.Run(tc.key, func(t *testing.T) {
			e := testEnv()
			e[tc.key] = tc.value
			scope := "media"
			if tc.key == "EVIDENCE_ARCHIVE_PREFIX" {
				scope = "evidence"
			}
			if tc.key == "BACKUP_PREFIX" {
				scope = "backup"
			}
			if _, err := parse(append(args("object-roundtrip"), "--scope", scope), func(k string) string { return e[k] }); err == nil {
				t.Fatal("unsafe setting admitted")
			}
		})
	}
	for _, extra := range [][]string{{"--key", "other"}, {"--payload", "arbitrary"}, {"positional"}, {"--account", "111122223333"}, {"--scope", "media"}, {"--role-arn", testRole + "/nested"}, {"--mode", "unknown"}, {"--workspace-id", "tea-*"}, {"--environment-id", "evm-*"}, {"--workspace-id", ""}, {"--environment-id", ""}} {
		e := testEnv()
		if _, err := parse(append(args("identity"), extra...), func(k string) string { return e[k] }); err == nil {
			t.Fatal("unsafe arguments admitted")
		}
	}
}
func TestIdentityMismatchMalformedAndSanitized(t *testing.T) {
	o := parsed(t, "identity")
	good, err := check(context.Background(), o, identityFunc(goodIdentity), nil)
	if err != nil || !good.IdentityVerified || good.RotationVerified || good.Object != nil {
		t.Fatal("identity result", err)
	}
	for _, kind := range []string{"nil", "account", "role", "user", "session", "error"} {
		t.Run(kind, func(t *testing.T) {
			f := identityFunc(func(ctx context.Context) (*sts.GetCallerIdentityOutput, error) {
				r, _ := goodIdentity(ctx)
				switch kind {
				case "nil":
					return nil, nil
				case "account":
					r.Account = aws.String("111122223333")
				case "role":
					r.Arn = aws.String("arn:aws:sts::374315430813:assumed-role/aggro-api-extra/synthetic")
				case "user":
					r.UserId = nil
				case "session":
					r.Arn = aws.String("arn:aws:sts::374315430813:assumed-role/aggro-api/secret\nvalue")
				case "error":
					return nil, errors.New("synthetic-secret-canary")
				}
				return r, nil
			})
			_, err := check(context.Background(), o, f, nil)
			if err == nil || strings.Contains(err.Error(), "synthetic-secret-canary") {
				t.Fatal("identity failure admitted or exposed")
			}
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel()
	_, err = check(ctx, o, identityFunc(func(ctx context.Context) (*sts.GetCallerIdentityOutput, error) { <-ctx.Done(); return nil, ctx.Err() }), nil)
	if err == nil {
		t.Fatal("timeout accepted")
	}
}

type objectsFake struct {
	t     *testing.T
	mode  string
	calls int
}

func (f *objectsFake) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.calls++
	b, _ := io.ReadAll(in.Body)
	if string(b) != payload || aws.ToString(in.Key) != "cardano/"+qualificationKey || aws.ToString(in.IfNoneMatch) != "*" {
		f.t.Fatal("unbounded payload/key or mutable upload")
	}
	if f.mode == "error" {
		return nil, errors.New("synthetic-secret-canary")
	}
	if f.mode == "nil-put" {
		return nil, nil
	}
	sum := sha256.Sum256([]byte(payload))
	v := "exact-version"
	if f.mode == "unversioned" {
		v = "null"
	}
	return &s3.PutObjectOutput{VersionId: aws.String(v), ChecksumSHA256: aws.String(base64.StdEncoding.EncodeToString(sum[:]))}, nil
}
func (f *objectsFake) HeadObject(_ context.Context, in *s3.HeadObjectInput, _ ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	f.calls++
	if aws.ToString(in.VersionId) != "exact-version" {
		f.t.Fatal("HEAD lost exact version")
	}
	if f.mode == "nil-head" {
		return nil, nil
	}
	sum := sha256.Sum256([]byte(payload))
	return &s3.HeadObjectOutput{VersionId: aws.String("exact-version"), ContentLength: aws.Int64(int64(len(payload))), ChecksumSHA256: aws.String(base64.StdEncoding.EncodeToString(sum[:]))}, nil
}
func (f *objectsFake) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.calls++
	if aws.ToString(in.VersionId) != "exact-version" {
		f.t.Fatal("GET lost exact version")
	}
	if f.mode == "nil-get" {
		return nil, nil
	}
	b, v := payload, "exact-version"
	if f.mode == "corrupt" {
		b = strings.Repeat("x", len(payload))
	}
	if f.mode == "wrong-version" {
		v = "other-version"
	}
	return &s3.GetObjectOutput{VersionId: aws.String(v), ContentLength: aws.Int64(int64(len(payload))), Body: io.NopCloser(strings.NewReader(b))}, nil
}
func TestImmutableExactVersionRoundtrip(t *testing.T) {
	o := parsed(t, "object-roundtrip")
	for _, mode := range []string{"ok", "error", "nil-put", "unversioned", "nil-head", "nil-get", "corrupt", "wrong-version"} {
		t.Run(mode, func(t *testing.T) {
			fake := &objectsFake{t: t, mode: mode}
			out, err := check(context.Background(), o, identityFunc(goodIdentity), &objectstore.Store{Client: fake, Bucket: o.Bucket, Prefix: o.Prefix})
			if mode == "ok" {
				if err != nil || out.Object == nil || out.Object.VersionID != "exact-version" || fake.calls != 3 {
					t.Fatal("roundtrip failed", err)
				}
			} else if err == nil || strings.Contains(err.Error(), "synthetic-secret-canary") {
				t.Fatal("malformed object admitted or secret leaked")
			}
		})
	}
	fake := &objectsFake{t: t}
	_, err := check(context.Background(), o, identityFunc(func(context.Context) (*sts.GetCallerIdentityOutput, error) { return nil, errors.New("denied") }), &objectstore.Store{Client: fake, Bucket: o.Bucket, Prefix: o.Prefix})
	if err == nil || fake.calls != 0 {
		t.Fatal("object accessed before identity admission")
	}
}
func TestStrictRenderCredentialsCannotUseAlternateSources(t *testing.T) {
	for _, key := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_PROFILE", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_ENDPOINT_URL_STS"} {
		t.Run(key, func(t *testing.T) {
			for _, entry := range os.Environ() {
				k, _, _ := strings.Cut(entry, "=")
				if strings.HasPrefix(k, "AWS_") {
					t.Setenv(k, "")
				}
			}
			for k, v := range testEnv() {
				t.Setenv(k, v)
			}
			t.Setenv("AWS_REGION", "us-east-2")
			file := filepath.Join(t.TempDir(), "token")
			if err := os.WriteFile(file, []byte("synthetic-token"), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", file)
			t.Setenv(key, "synthetic-secret-canary")
			var out strings.Builder
			err := run(context.Background(), args("identity"), &out)
			if err == nil || out.Len() != 0 || strings.Contains(err.Error(), "synthetic-secret-canary") {
				t.Fatal("alternate credentials admitted or exposed")
			}
		})
	}

}
