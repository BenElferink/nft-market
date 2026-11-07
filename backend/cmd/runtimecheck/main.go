// runtimecheck is a bounded, synthetic native acceptance tool, not an app role.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/benelferink/nft-market/backend/internal/awsidentity"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
)

const account = "374315430813"
const payload = "aggro.native-acceptance.objectstore.v1\x00synthetic-nontransaction-fixture\n"
const qualificationKey = "qualification/runtimecheck-v1.bin"

var rolePattern = regexp.MustCompile(`^arn:aws:iam::374315430813:role/([A-Za-z0-9_+=,.@-]{1,64})$`)
var workspacePattern = regexp.MustCompile(`^tea-[a-z0-9]{20}$`)
var environmentPattern = regexp.MustCompile(`^(evm-[a-z0-9]{20}|default)$`)
var servicePattern = regexp.MustCompile(`^(srv|crn)-[a-z0-9]{20}$`)
var sessionPattern = regexp.MustCompile(`^[A-Za-z0-9_+=,.@-]{2,64}$`)

type options struct {
	Mode, Account, RoleARN, WorkspaceID, EnvironmentID, ServiceID, Scope, Bucket, Prefix string
	RotationTimeout                                                                      time.Duration
}
type identityClient interface {
	GetCallerIdentity(context.Context, *sts.GetCallerIdentityInput, ...func(*sts.Options)) (*sts.GetCallerIdentityOutput, error)
}
type result struct {
	ProviderRepresentation string               `json:"providerRepresentation,omitempty"`
	Mode                   string               `json:"mode"`
	Account                string               `json:"account"`
	RoleARN                string               `json:"roleArn"`
	WorkspaceID            string               `json:"workspaceId"`
	EnvironmentID          string               `json:"environmentId"`
	ServiceID              string               `json:"serviceId"`
	IdentityVerified       bool                 `json:"identityVerified"`
	Object                 *objectstore.Locator `json:"object,omitempty"`
	RotationVerified       bool                 `json:"rotationVerified"`
	Rotation               *rotationEvidence    `json:"rotation,omitempty"`
	KMS                    *kmsEvidence         `json:"kms,omitempty"`
}

func parse(args []string, env func(string) string) (options, error) {
	var o options
	f := flag.NewFlagSet("runtimecheck", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&o.Mode, "mode", "", "")
	f.StringVar(&o.Account, "account", "", "")
	f.StringVar(&o.RoleARN, "role-arn", "", "")
	f.StringVar(&o.WorkspaceID, "workspace-id", "", "")
	f.StringVar(&o.EnvironmentID, "environment-id", "", "")
	f.StringVar(&o.ServiceID, "service-id", "", "")
	f.StringVar(&o.Scope, "scope", "", "")
	f.DurationVar(&o.RotationTimeout, "rotation-timeout", rotationDeadline, "")
	if f.Parse(args) != nil || f.NArg() != 0 || o.Account != account || !rolePattern.MatchString(o.RoleARN) || !workspacePattern.MatchString(o.WorkspaceID) || !environmentPattern.MatchString(o.EnvironmentID) || !servicePattern.MatchString(o.ServiceID) || env("RENDER_SERVICE_ID") != o.ServiceID || env("AWS_ROLE_ARN") != o.RoleARN || env("RUNTIME_PLATFORM") != "render" || env("MARKET_IS_LIVE") != "false" {
		return o, errors.New("invalid runtime acceptance identity or arguments")
	}
	rotationTimeoutSet := false
	f.Visit(func(v *flag.Flag) {
		if v.Name == "rotation-timeout" {
			rotationTimeoutSet = true
		}
	})
	if (rotationTimeoutSet && o.Mode != "identity-rotation") || !validRotationTimeout(o.RotationTimeout) {
		return o, errors.New("invalid rotation timeout")
	}
	switch o.Mode {
	case "identity", "identity-rotation":
		if o.Scope != "" {
			return o, errors.New("identity mode accepts no object scope")
		}
	case "kms-metadata", "kms-synthetic":
		if !kmsTarget(o) || (env("AWS_KMS_KEY_ARN") != "" && env("AWS_KMS_KEY_ARN") != qualificationKMSKey) {
			return o, errors.New("invalid KMS qualification target")
		}
	case "object-roundtrip":
		switch o.Scope {
		case "media":
			o.Bucket, o.Prefix = env("MEDIA_BUCKET"), "cardano/"
		case "evidence":
			o.Bucket, o.Prefix = env("EVIDENCE_ARCHIVE_BUCKET"), env("EVIDENCE_ARCHIVE_PREFIX")
			if o.Prefix != "evidence/" {
				return o, errors.New("unapproved evidence prefix")
			}
		case "backup":
			o.Bucket, o.Prefix = env("BACKUP_BUCKET"), env("BACKUP_PREFIX")
			if o.Prefix != "database/" {
				return o, errors.New("unapproved backup prefix")
			}
		default:
			return o, errors.New("invalid object scope")
		}
		l := objectstore.Locator{Bucket: o.Bucket, Key: o.Prefix + qualificationKey, VersionID: "preflight", SHA256: strings.Repeat("0", 64), Size: int64(len(payload))}
		if l.Validate() != nil {
			return o, errors.New("invalid qualification object configuration")
		}
	default:
		return o, errors.New("invalid runtime acceptance mode")
	}
	return o, nil
}
func check(ctx context.Context, o options, identity identityClient, objects *objectstore.Store) (result, error) {
	out := result{Mode: o.Mode, Account: o.Account, RoleARN: o.RoleARN, WorkspaceID: o.WorkspaceID, EnvironmentID: o.EnvironmentID, ServiceID: o.ServiceID}
	if err := ctx.Err(); err != nil {
		return result{}, classifyFailure(stageIdentity, err)
	}
	got, err := identity.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return result{}, classifyFailure(stageIdentity, err)
	}
	if got == nil {
		return result{}, diagnostic(stageIdentity, "empty_response")
	}
	role := strings.TrimPrefix(o.RoleARN, "arn:aws:iam::"+account+":role/")
	prefix := "arn:aws:sts::" + account + ":assumed-role/" + role + "/"
	arn := aws.ToString(got.Arn)
	session := strings.TrimPrefix(arn, prefix)
	if aws.ToString(got.Account) != account || !strings.HasPrefix(arn, prefix) || !sessionPattern.MatchString(session) || !strings.HasSuffix(aws.ToString(got.UserId), ":"+session) || strings.TrimSuffix(aws.ToString(got.UserId), ":"+session) == "" {
		return result{}, diagnostic(stageIdentity, "role_mismatch")
	}
	if ctx.Err() != nil {
		return result{}, classifyFailure(stageIdentity, ctx.Err())
	}
	out.IdentityVerified = true
	if o.Mode == "object-roundtrip" {
		if objects == nil || objects.Bucket != o.Bucket || objects.Prefix != o.Prefix {
			return result{}, diagnostic(stageObject, "scope_mismatch")
		}
		locator, err := objects.PutBytes(ctx, o.Prefix+qualificationKey, []byte(payload), "application/octet-stream")
		if err != nil {
			return result{}, diagnostic(stageObject, "upload_failed")
		}
		var received bytes.Buffer
		if err = objects.Copy(ctx, locator, &received); err != nil || !bytes.Equal(received.Bytes(), []byte(payload)) {
			return result{}, diagnostic(stageObject, "exact_version_read_failed")
		}
		sha := sha256.Sum256([]byte(payload))
		if locator.SHA256 != hex.EncodeToString(sha[:]) || locator.Key != o.Prefix+qualificationKey || locator.Size != int64(len(payload)) || ctx.Err() != nil {
			return result{}, diagnostic(stageObject, "verification_failed")
		}
		out.Object = &locator
	}
	return out, nil
}
func run(ctx context.Context, args []string, w io.Writer) error {
	o, err := parse(args, os.Getenv)
	if err != nil {
		return diagnostic(stageArguments, "invalid")
	}
	limit := 30 * time.Second
	if o.Mode == "identity-rotation" {
		limit = o.RotationTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cfg, err := awsidentity.LoadRenderConfig(ctx)
	if err != nil {
		return diagnostic(stageConfig, "refused")
	}
	if c, ok := cfg.HTTPClient.(interface{ CloseIdleConnections() }); ok {
		defer c.CloseIdleConnections()
	}
	if o.Mode == "identity-rotation" {
		out, err := checkRotation(ctx, o, cfg, os.Getenv("AWS_WEB_IDENTITY_TOKEN_FILE"), nativeRotationTiming)
		if err != nil {
			return err
		}
		if json.NewEncoder(w).Encode(out) != nil {
			return diagnostic(stageOutput, "unavailable")
		}
		return nil
	}
	cfg, representation := oneAttemptConfig(cfg, o, os.Getenv("AWS_WEB_IDENTITY_TOKEN_FILE"))
	var objects *objectstore.Store
	if o.Mode == "object-roundtrip" {
		objects = &objectstore.Store{Client: s3.NewFromConfig(cfg), Bucket: o.Bucket, Prefix: o.Prefix}
	}
	var out result
	if o.Mode == "kms-metadata" || o.Mode == "kms-synthetic" {
		out, err = checkKMS(ctx, o, sts.NewFromConfig(cfg), kms.NewFromConfig(cfg))
	} else {
		out, err = check(ctx, o, sts.NewFromConfig(cfg), objects)
	}
	if err != nil {
		return err
	}
	out.ProviderRepresentation = aws.ToString(representation.Load())
	if json.NewEncoder(w).Encode(out) != nil {
		return diagnostic(stageOutput, "unavailable")
	}
	return nil
}

func oneAttemptConfig(cfg aws.Config, o options, tokenFile string) (aws.Config, *atomic.Pointer[string]) {
	return credentialConfig(cfg, o, tokenFile, nil)
}

func credentialConfig(cfg aws.Config, o options, tokenFile string, rotation *rotationObservation) (aws.Config, *atomic.Pointer[string]) {
	// Rebuild only the SDK web-identity cache after strict loader validation, so
	// its STS exchange also has one attempt. No alternate credential source exists.
	cfg.RetryMaxAttempts = 1
	cfg.Retryer = func() aws.Retryer { return retry.NewStandard(func(o *retry.StandardOptions) { o.MaxAttempts = 1 }) }
	representation := new(atomic.Pointer[string])
	exchange := verifiedExchange{client: sts.NewFromConfig(cfg), expected: o, representation: representation, rotation: rotation}
	provider := stscreds.NewWebIdentityRoleProvider(exchange, o.RoleARN, diagnosticTokenFile(tokenFile), func(opts *stscreds.WebIdentityRoleOptions) {
		if rotation != nil {
			opts.Duration = rotationCredentialDuration
		}
	})
	// Default cache options have zero early-expiry window and no jitter.
	cfg.Credentials = aws.NewCredentialsCache(provider)
	return cfg, representation
}

type diagnosticTokenFile string

func (f diagnosticTokenFile) GetIdentityToken() ([]byte, error) {
	// Read the rotating file just as the SDK does, but classify before its
	// IdentityTokenFile formats the path and drops the underlying errno.
	token, err := readBoundedToken(string(f))
	if err == nil {
		return token, nil
	}
	var known *diagnosticFailure
	if errors.As(err, &known) {
		return nil, known
	}
	switch {
	case errors.Is(err, os.ErrPermission):
		return nil, diagnostic(stageExchange, "token_file_permission_denied")
	case errors.Is(err, os.ErrNotExist):
		return nil, diagnostic(stageExchange, "token_file_missing")
	default:
		return nil, diagnostic(stageExchange, "token_file_unavailable")
	}
}

// The authenticated STS response, not local environment or an unverified JWT,
// binds cached credentials to the reviewed Render workspace/environment/service.
type verifiedExchange struct {
	client         stscreds.AssumeRoleWithWebIdentityAPIClient
	expected       options
	representation *atomic.Pointer[string]
	rotation       *rotationObservation
}

func (v verifiedExchange) AssumeRoleWithWebIdentity(ctx context.Context, in *sts.AssumeRoleWithWebIdentityInput, opts ...func(*sts.Options)) (*sts.AssumeRoleWithWebIdentityOutput, error) {
	if in == nil || aws.ToString(in.RoleArn) != v.expected.RoleARN {
		return nil, diagnostic(stageExchange, "role_mismatch")
	}
	if v.rotation != nil {
		if err := v.rotation.begin(in); err != nil {
			return nil, err
		}
	}
	out, err := v.client.AssumeRoleWithWebIdentity(ctx, in, opts...)
	if err != nil {
		return nil, classifyFailure(stageExchange, err)
	}
	if ctx.Err() != nil {
		return nil, classifyFailure(stageExchange, ctx.Err())
	}
	if out == nil {
		return nil, diagnostic(stageExchange, "empty_response")
	}
	subject := "workspace:" + v.expected.WorkspaceID + ":environment:" + v.expected.EnvironmentID + ":service:" + v.expected.ServiceID
	// AWS documents both the issuer URL and the registered provider ARN as
	// response representations. Match exact derived identities, never normalize.
	provider := aws.ToString(out.Provider)
	var representation string
	switch provider {
	case "https://oidc.render.com/" + v.expected.WorkspaceID:
		representation = "https_issuer"
	case "arn:aws:iam::" + account + ":oidc-provider/oidc.render.com/" + v.expected.WorkspaceID:
		representation = "iam_oidc_provider_arn"
	default:
		return nil, diagnostic(stageExchange, "issuer_mismatch")
	}
	if aws.ToString(out.Audience) != "sts.amazonaws.com" {
		return nil, diagnostic(stageExchange, "audience_mismatch")
	}
	if aws.ToString(out.SubjectFromWebIdentityToken) != subject {
		return nil, diagnostic(stageExchange, "subject_mismatch")
	}
	if out.Credentials == nil || aws.ToString(out.Credentials.AccessKeyId) == "" || aws.ToString(out.Credentials.SecretAccessKey) == "" || aws.ToString(out.Credentials.SessionToken) == "" || out.Credentials.Expiration == nil || !out.Credentials.Expiration.After(time.Now()) {
		return nil, diagnostic(stageExchange, "credentials_malformed_or_expired")
	}
	if v.rotation != nil {
		if err := v.rotation.accept(in, out); err != nil {
			return nil, err
		}
	}
	if v.representation != nil {
		v.representation.Store(&representation)
	}
	return out, nil
}

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout); err != nil {
		_, _ = io.WriteString(os.Stderr, safeFailureMessage(err)+"\n")
		os.Exit(1)
	}
}
