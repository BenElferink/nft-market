package awsidentity

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
)

type syntheticHTTP func(*http.Request) (*http.Response, error)

func (f syntheticHTTP) Do(r *http.Request) (*http.Response, error) { return f(r) }

func renderEnvironment(t *testing.T) string {
	t.Helper()
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "AWS_") {
			t.Setenv(key, "")
		}
	}
	t.Setenv("AWS_REGION", Region)
	t.Setenv("AWS_ROLE_ARN", "arn:aws:iam::111122223333:role/aggro-authorizer")
	file := filepath.Join(t.TempDir(), "render-oidc-token")
	if err := os.WriteFile(file, []byte("synthetic-token-one"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", file)
	return file
}

func TestRenderOIDCUsesRotatingTokenFileAndRegionalSTS(t *testing.T) {
	file := renderEnvironment(t)
	calls := 0
	client := syntheticHTTP(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Scheme != "https" || r.URL.Host != "sts.us-east-2.amazonaws.com" || r.Method != "POST" {
			t.Fatalf("wrong STS endpoint: %s", r.URL)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		token := "synthetic-token-one"
		if calls == 2 {
			token = "synthetic-token-two"
		}
		if r.Form.Get("Action") != "AssumeRoleWithWebIdentity" || r.Form.Get("RoleArn") != os.Getenv("AWS_ROLE_ARN") || r.Form.Get("WebIdentityToken") != token {
			t.Fatal("SDK lost exact role or rotating token")
		}
		if r.Header.Get("Authorization") != "" {
			t.Fatal("web identity used alternate signing credentials")
		}
		// Already-expired credentials force the next retrieval to refresh its token.
		body := fmt.Sprintf(`<AssumeRoleWithWebIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><AssumeRoleWithWebIdentityResult><Credentials><AccessKeyId>synthetic-access-%d</AccessKeyId><SecretAccessKey>synthetic-secret</SecretAccessKey><SessionToken>synthetic-session</SessionToken><Expiration>2000-01-01T00:00:00Z</Expiration></Credentials><AssumedRoleUser><Arn>arn:aws:sts::111122223333:assumed-role/aggro-authorizer/synthetic</Arn><AssumedRoleId>synthetic:session</AssumedRoleId></AssumedRoleUser></AssumeRoleWithWebIdentityResult><ResponseMetadata><RequestId>synthetic</RequestId></ResponseMetadata></AssumeRoleWithWebIdentityResponse>`, calls)
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/xml"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	cfg, err := loadRenderConfig(context.Background(), client)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 0 || cfg.Region != Region || cfg.Credentials == nil {
		t.Fatal("loader contacted STS or lost region")
	}
	for attempt := 0; attempt < 2; attempt++ {
		if attempt == 1 {
			if err := os.WriteFile(file, []byte("synthetic-token-two"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		creds, err := cfg.Credentials.Retrieve(context.Background())
		if err != nil || !creds.CanExpire || creds.Expires.After(time.Now()) {
			t.Fatalf("OIDC retrieval: %v", err)
		}
	}
	if calls != 2 {
		t.Fatalf("SDK did not refresh expired credentials: calls=%d", calls)
	}
}

func TestRenderOIDCRejectsCredentialEndpointAndRegionFallbacks(t *testing.T) {
	cases := map[string]string{
		"AWS_ACCESS_KEY_ID": "synthetic", "AWS_ACCESS_KEY": "synthetic", "AWS_SECRET_ACCESS_KEY": "synthetic", "AWS_SECRET_KEY": "synthetic", "AWS_SESSION_TOKEN": "synthetic", "AWS_SECURITY_TOKEN": "synthetic",
		"AWS_PROFILE": "default", "AWS_DEFAULT_PROFILE": "default", "AWS_CONFIG_FILE": "/tmp/config", "AWS_SHARED_CREDENTIALS_FILE": "/tmp/credentials", "AWS_CA_BUNDLE": "/tmp/ca",
		"AWS_CONTAINER_CREDENTIALS_FULL_URI": "http://169.254.170.2/credentials", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI": "/credentials", "AWS_CONTAINER_AUTHORIZATION_TOKEN": "synthetic", "AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE": "/tmp/token",
		"AWS_ENDPOINT_URL": "https://override.invalid", "AWS_ENDPOINT_URL_KMS": "https://override.invalid", "AWS_ENDPOINT_URL_STS": "https://override.invalid", "AWS_ENDPOINT_URL_FUTURE_SERVICE": "https://override.invalid",
		"AWS_REGION": "us-east-1", "AWS_DEFAULT_REGION": "us-west-2", "AWS_ROLE_ARN": "authorizer", "AWS_WEB_IDENTITY_TOKEN_FILE": "relative/token",
	}
	for key, value := range cases {
		t.Run(key, func(t *testing.T) {
			renderEnvironment(t)
			t.Setenv(key, value)
			_, err := loadRenderConfig(context.Background(), syntheticHTTP(func(*http.Request) (*http.Response, error) { t.Fatal("unsafe config performed I/O"); return nil, nil }))
			if err == nil {
				t.Fatal("unsafe fallback accepted")
			}
			if strings.Contains(err.Error(), value) {
				t.Fatal("configuration value leaked in error")
			}
		})
	}
}

func TestRenderOIDCTokenFileUnavailableNeverFallsBack(t *testing.T) {
	for _, mode := range []string{"missing", "empty", "directory", "oversized"} {
		t.Run(mode, func(t *testing.T) {
			file := renderEnvironment(t)
			switch mode {
			case "missing":
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			case "empty":
				if err := os.WriteFile(file, nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "directory":
				t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", filepath.Dir(file))
			case "oversized":
				if err := os.WriteFile(file, make([]byte, 1024*1024+1), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := LoadRenderConfig(context.Background()); err == nil {
				t.Fatal("invalid token file accepted")
			}
		})
	}
}

func TestRenderOIDCProductionTransportHasNoProxyRedirectOrTLSOverrides(t *testing.T) {
	renderEnvironment(t)
	cfg, err := LoadRenderConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	client, ok := cfg.HTTPClient.(*http.Client)
	if !ok {
		t.Fatal("unexpected HTTP client")
	}
	tr, ok := client.Transport.(*http.Transport)
	if !ok || tr.Proxy != nil || tr.DialTLS != nil || tr.DialTLSContext != nil || tr.TLSClientConfig.InsecureSkipVerify {
		t.Fatal("unsafe credential transport")
	}
	if client.CheckRedirect(nil, nil) != http.ErrUseLastResponse || client.Timeout <= 0 {
		t.Fatal("unbounded or redirecting client")
	}
	tr.CloseIdleConnections()
	if _, ok := cfg.Credentials.(*aws.CredentialsCache); !ok {
		t.Fatal("rotating credentials are not cached")
	}
}

// The verification stores' transport differs from the default only in its
// connection caps, so TLS, timeouts and redirects cannot drift between them.
func TestRenderConnsTransportDiffersOnlyInConnectionCaps(t *testing.T) {
	transport := func(conns, idle int) (*http.Client, *http.Transport) {
		t.Helper()
		c, err := renderHTTPClient(conns, idle)
		if err != nil {
			t.Fatal(err)
		}
		return c, c.Transport.(*http.Transport)
	}
	defClient, def := transport(4, 2)
	wideClient, wide := transport(32, 32)
	if def.MaxConnsPerHost != 4 || def.MaxIdleConns != 8 || def.MaxIdleConnsPerHost != 2 {
		t.Fatal("default connection caps changed", def.MaxConnsPerHost, def.MaxIdleConns, def.MaxIdleConnsPerHost)
	}
	if wide.MaxConnsPerHost != 32 || wide.MaxIdleConns != 64 || wide.MaxIdleConnsPerHost != 32 {
		t.Fatal("wide connection caps", wide.MaxConnsPerHost, wide.MaxIdleConns, wide.MaxIdleConnsPerHost)
	}
	a, b := def.Clone(), wide.Clone()
	if (a.DialContext == nil) != (b.DialContext == nil) || a.DialContext == nil {
		t.Fatal("dialer missing")
	}
	a.DialContext, b.DialContext = nil, nil
	b.MaxConnsPerHost, b.MaxIdleConns, b.MaxIdleConnsPerHost = a.MaxConnsPerHost, a.MaxIdleConns, a.MaxIdleConnsPerHost
	if !reflect.DeepEqual(a, b) {
		t.Fatal("transports differ beyond connection caps")
	}
	if defClient.Timeout != wideClient.Timeout || wideClient.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("clients differ beyond connection caps")
	}
	for _, bad := range [][2]int{{0, 0}, {33, 33}, {-1, 1}, {4, 5}, {4, 0}} {
		if _, err := renderHTTPClient(bad[0], bad[1]); err == nil {
			t.Fatal("connection cap accepted", bad)
		}
	}
	renderEnvironment(t)
	for _, conns := range []int{0, 33} {
		if _, err := LoadRenderConfigConns(context.Background(), conns); err == nil {
			t.Fatal("out-of-range conns accepted", conns)
		}
	}
	cfg, err := LoadRenderConfigConns(context.Background(), 32)
	if err != nil || cfg.HTTPClient.(*http.Client).Transport.(*http.Transport).MaxConnsPerHost != 32 {
		t.Fatal("conns config", err)
	}
}
