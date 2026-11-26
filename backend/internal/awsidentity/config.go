// Package awsidentity loads only Render's rotating web-identity credentials.
package awsidentity

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/ec2/imds"
)

const Region = "us-east-2"

var roleARN = regexp.MustCompile(`^arn:aws:iam::[0-9]{12}:role/(?:[A-Za-z0-9_+=,.@-]+/)*[A-Za-z0-9_+=,.@-]{1,64}$`)

// MaxConns bounds LoadRenderConfigConns. S3 speaks HTTP/1.1, so the per-host
// connection cap is the store's request concurrency.
const MaxConns = 32

// LoadRenderConfig accepts no static credential or endpoint fallback. Render
// supplies AWS_WEB_IDENTITY_TOKEN_FILE after AWS_ROLE_ARN is configured. The SDK
// re-reads that token file when its cached STS credentials expire. It allows 4
// connections per host.
func LoadRenderConfig(ctx context.Context) (aws.Config, error) {
	client, err := renderHTTPClient(4, 2)
	if err != nil {
		return aws.Config{}, err
	}
	return loadRenderConfig(ctx, client)
}

// LoadRenderConfigConns is LoadRenderConfig with conns (1..MaxConns) connections
// per host, all of which may stay idle for reuse. Only the three connection caps
// differ from LoadRenderConfig.
func LoadRenderConfigConns(ctx context.Context, conns int) (aws.Config, error) {
	client, err := renderHTTPClient(conns, conns)
	if err != nil {
		return aws.Config{}, err
	}
	return loadRenderConfig(ctx, client)
}

func renderHTTPClient(conns, idlePerHost int) (*http.Client, error) {
	if conns < 1 || conns > MaxConns {
		return nil, errors.New("Render AWS connection cap must be between 1 and 32")
	}
	if idlePerHost < 1 || idlePerHost > conns {
		return nil, errors.New("Render AWS idle connection cap must be between 1 and the connection cap")
	}
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 15 * time.Second,
		MaxConnsPerHost:       conns,
		MaxIdleConns:          2 * conns,
		MaxIdleConnsPerHost:   idlePerHost,
		IdleConnTimeout:       60 * time.Second,
	}
	return &http.Client{Transport: transport, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

func loadRenderConfig(ctx context.Context, client aws.HTTPClient) (aws.Config, error) {
	if os.Getenv("AWS_REGION") != Region || os.Getenv("AWS_DEFAULT_REGION") != "" && os.Getenv("AWS_DEFAULT_REGION") != Region {
		return aws.Config{}, errors.New("Render AWS region must be us-east-2")
	}
	if !roleARN.MatchString(os.Getenv("AWS_ROLE_ARN")) {
		return aws.Config{}, errors.New("Render requires an exact AWS IAM role ARN")
	}
	for _, key := range []string{"AWS_ACCESS_KEY_ID", "AWS_ACCESS_KEY", "AWS_SECRET_ACCESS_KEY", "AWS_SECRET_KEY", "AWS_SESSION_TOKEN", "AWS_SECURITY_TOKEN", "AWS_PROFILE", "AWS_DEFAULT_PROFILE", "AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONTAINER_CREDENTIALS_FULL_URI", "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "AWS_CONTAINER_AUTHORIZATION_TOKEN", "AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", "AWS_CA_BUNDLE"} {
		if os.Getenv(key) != "" {
			return aws.Config{}, errors.New("Render AWS configuration forbids alternate credentials, profiles and trust overrides")
		}
	}
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		if (key == "AWS_ENDPOINT_URL" || strings.HasPrefix(key, "AWS_ENDPOINT_URL_")) && value != "" {
			return aws.Config{}, errors.New("Render AWS configuration forbids custom endpoints")
		}
	}
	tokenPath := os.Getenv("AWS_WEB_IDENTITY_TOKEN_FILE")
	if !filepath.IsAbs(tokenPath) {
		return aws.Config{}, errors.New("Render OIDC token file must have an absolute path")
	}
	info, err := os.Stat(tokenPath)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 1024*1024 {
		return aws.Config{}, errors.New("Render OIDC token file is unavailable or invalid")
	}
	return awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion(Region),
		awsconfig.WithSharedConfigFiles([]string{}),
		awsconfig.WithSharedCredentialsFiles([]string{}),
		awsconfig.WithEC2IMDSClientEnableState(imds.ClientDisabled),
		awsconfig.WithHTTPClient(client),
		awsconfig.WithRetryMaxAttempts(2),
	)
}
