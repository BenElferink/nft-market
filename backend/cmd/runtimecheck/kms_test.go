package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// Public DER from the existing operator receipt; no private key or signature.
const qualificationPublicDER = "MCowBQYDK2VwAyEAHReSKFz9hCWQlfcBx7gu7PMYoPYVIlelipWPJG3mtPs="

func TestKMSChallengeFixtureIdentity(t *testing.T) {
	// Independently computed from the reviewed literal bytes with Python hashlib;
	// changing the domain, NUL or newline requires a new reviewed fixture identity.
	challenge := kmsChallenge()
	if hex.EncodeToString(challenge[:]) != "62886286deb5d8272b9dfac8a962ffe5da37b85c6029dd1cb5d942317ccdfa0f" || kmsChallengeID != "aggro.runtimecheck.kms.synthetic.v1" {
		t.Fatal("fixed synthetic challenge changed")
	}
}

func kmsArgs(mode string) []string {
	return []string{"--mode", mode, "--account", account, "--role-arn", qualificationKMSRole, "--service-id", qualificationKMSService, "--workspace-id", qualificationKMSWorkspace, "--environment-id", qualificationKMSEnvironment}
}
func kmsEnv() map[string]string {
	return map[string]string{"RUNTIME_PLATFORM": "render", "MARKET_IS_LIVE": "false", "AWS_ROLE_ARN": qualificationKMSRole, "RENDER_SERVICE_ID": qualificationKMSService}
}
func kmsOptions(t *testing.T, mode string) options {
	t.Helper()
	env := kmsEnv()
	o, err := parse(kmsArgs(mode), func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	return o
}
func kmsIdentity(context.Context) (*sts.GetCallerIdentityOutput, error) {
	return &sts.GetCallerIdentityOutput{Account: aws.String(account), Arn: aws.String("arn:aws:sts::374315430813:assumed-role/aggro-render-authorizer/fixture"), UserId: aws.String("FIXTURE:fixture")}, nil
}

type kmsFixture struct {
	t                        *testing.T
	publicCalls, signCalls   int
	metadata                 func(*kms.GetPublicKeyOutput) *kms.GetPublicKeyOutput
	signature                func(*kms.SignOutput) *kms.SignOutput
	failPublic, failSign     bool
	cancelPublic, cancelSign context.CancelFunc
	key                      ed25519.PrivateKey
	mutateInput              bool
}

func (f *kmsFixture) GetPublicKey(ctx context.Context, in *kms.GetPublicKeyInput, _ ...func(*kms.Options)) (*kms.GetPublicKeyOutput, error) {
	f.publicCalls++
	deadline, ok := ctx.Deadline()
	if !ok || time.Until(deadline) > 30*time.Second || aws.ToString(in.KeyId) != qualificationKMSKey {
		f.t.Fatal("unbounded metadata request")
	}
	if f.cancelPublic != nil {
		f.cancelPublic()
	}
	if f.failPublic {
		return nil, errors.New(secretCanary)
	}
	der, _ := base64.StdEncoding.DecodeString(qualificationPublicDER)
	out := &kms.GetPublicKeyOutput{KeyId: aws.String(qualificationKMSKey), KeySpec: types.KeySpecEccNistEdwards25519, KeyUsage: types.KeyUsageTypeSignVerify, SigningAlgorithms: []types.SigningAlgorithmSpec{types.SigningAlgorithmSpecEd25519Sha512}, PublicKey: der}
	if f.metadata != nil {
		out = f.metadata(out)
	}
	return out, nil
}
func (f *kmsFixture) Sign(ctx context.Context, in *kms.SignInput, _ ...func(*kms.Options)) (*kms.SignOutput, error) {
	f.signCalls++
	deadline, ok := ctx.Deadline()
	challenge := kmsChallenge()
	if !ok || time.Until(deadline) > 30*time.Second || aws.ToString(in.KeyId) != qualificationKMSKey || in.MessageType != types.MessageTypeRaw || in.SigningAlgorithm != types.SigningAlgorithmSpecEd25519Sha512 || !bytes.Equal(in.Message, challenge[:]) {
		f.t.Fatal("unbounded or nonfixed signing request")
	}
	if f.cancelSign != nil {
		f.cancelSign()
	}
	if f.failSign {
		return nil, errors.New(secretCanary)
	}
	if f.mutateInput {
		in.Message[0] ^= 1
	}
	out := &kms.SignOutput{KeyId: aws.String(qualificationKMSKey), SigningAlgorithm: types.SigningAlgorithmSpecEd25519Sha512, Signature: ed25519.Sign(f.key, in.Message)}
	if f.signature != nil {
		out = f.signature(out)
	}
	return out, nil
}
func TestKMSExactTargetAndNoCustomSigningInputs(t *testing.T) {
	for _, mode := range []string{"kms-metadata", "kms-synthetic"} {
		for _, extra := range [][]string{{"--message", secretCanary}, {"--file", secretCanary}, {"--cbor", secretCanary}, {"--key-arn", qualificationKMSKey}, {"--key-hash", qualificationKMSHash}, {"--scope", "media"}, {"--rotation-timeout", "20m"}, {"--account", "111122223333"}, {"--service-id", testService}, {"--workspace-id", testWorkspace}, {"--environment-id", testEnvironment}, {"--role-arn", testRole}, {secretCanary}} {
			env := kmsEnv()
			_, err := parse(append(kmsArgs(mode), extra...), func(k string) string { return env[k] })
			if err == nil || strings.Contains(err.Error(), secretCanary) {
				t.Fatal("arbitrary signing input admitted or echoed", extra[0])
			}
		}
		for _, key := range []string{"MARKET_IS_LIVE", "RUNTIME_PLATFORM", "AWS_KMS_KEY_ARN", "AWS_ROLE_ARN", "RENDER_SERVICE_ID"} {
			env := kmsEnv()
			env[key] = secretCanary
			_, err := parse(kmsArgs(mode), func(k string) string { return env[k] })
			if err == nil {
				t.Fatal("unsafe environment admitted", key)
			}
		}
	}
}
func TestKMSMetadataAdmissionAndFailureDoNotSign(t *testing.T) {
	cases := map[string]func(*kms.GetPublicKeyOutput) *kms.GetPublicKeyOutput{
		"valid": nil, "nil": func(*kms.GetPublicKeyOutput) *kms.GetPublicKeyOutput { return nil },
		"alias": func(v *kms.GetPublicKeyOutput) *kms.GetPublicKeyOutput {
			v.KeyId = aws.String("alias/authorizer")
			return v
		},
		"wrong-account": func(v *kms.GetPublicKeyOutput) *kms.GetPublicKeyOutput {
			v.KeyId = aws.String(strings.Replace(qualificationKMSKey, account, "111122223333", 1))
			return v
		},
		"wrong-key": func(v *kms.GetPublicKeyOutput) *kms.GetPublicKeyOutput {
			v.KeyId = aws.String(qualificationKMSKey + "x")
			return v
		},
		"wrong-spec": func(v *kms.GetPublicKeyOutput) *kms.GetPublicKeyOutput { v.KeySpec = types.KeySpecRsa2048; return v },
		"wrong-usage": func(v *kms.GetPublicKeyOutput) *kms.GetPublicKeyOutput {
			v.KeyUsage = types.KeyUsageTypeEncryptDecrypt
			return v
		},
		"wrong-algorithm": func(v *kms.GetPublicKeyOutput) *kms.GetPublicKeyOutput { v.SigningAlgorithms = nil; return v },
		"malformed-der": func(v *kms.GetPublicKeyOutput) *kms.GetPublicKeyOutput {
			v.PublicKey = bytes.Repeat([]byte{1}, 44)
			return v
		},
		"oversize-der": func(v *kms.GetPublicKeyOutput) *kms.GetPublicKeyOutput {
			v.PublicKey = bytes.Repeat([]byte{1}, 65536)
			return v
		},
		"wrong-public-key": func(v *kms.GetPublicKeyOutput) *kms.GetPublicKeyOutput { v.PublicKey[43] ^= 1; return v },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			f := &kmsFixture{t: t, metadata: mutate}
			out, err := checkKMS(context.Background(), kmsOptions(t, "kms-metadata"), identityFunc(kmsIdentity), f)
			if name == "valid" {
				if err != nil || !out.IdentityVerified || out.KMS == nil || !out.KMS.MetadataVerified || out.KMS.SyntheticSignatureVerified || out.KMS.MarketIsLive || out.RotationVerified || out.Object != nil || out.KMS.ChallengeID != "" {
					t.Fatal("invalid metadata receipt", err)
				}
				b, _ := json.Marshal(out)
				for _, s := range []string{qualificationPublicDER, `"signature":`, secretCanary, "fixture"} {
					if bytes.Contains(b, []byte(s)) {
						t.Fatal("receipt exposed unapproved material")
					}
				}
			} else if err == nil || out.KMS != nil {
				t.Fatal("metadata mismatch admitted")
			}
			if f.publicCalls != 1 || f.signCalls != 0 {
				t.Fatal("unexpected call count")
			}
			// The same metadata denials must precede the synthetic mode's signing call.
			if name != "valid" {
				f.publicCalls = 0
				_, err = checkKMS(context.Background(), kmsOptions(t, "kms-synthetic"), identityFunc(kmsIdentity), f)
				if err == nil || f.publicCalls != 1 || f.signCalls != 0 {
					t.Fatal("bad metadata reached Sign")
				}
			}
		})
	}
	for _, kind := range []string{"identity-error", "wrong-role", "metadata-error", "canceled-before", "canceled-public", "invalid-options"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := &kmsFixture{t: t}
			o := kmsOptions(t, "kms-synthetic")
			identity := identityFunc(kmsIdentity)
			switch kind {
			case "identity-error":
				identity = func(context.Context) (*sts.GetCallerIdentityOutput, error) { return nil, errors.New(secretCanary) }
			case "wrong-role":
				identity = identityFunc(goodIdentity)
			case "metadata-error":
				f.failPublic = true
			case "canceled-before":
				cancel()
			case "canceled-public":
				f.cancelPublic = cancel
			case "invalid-options":
				o.ServiceID = testService
			}
			out, err := checkKMS(ctx, o, identity, f)
			if err == nil || out.KMS != nil || strings.Contains(err.Error(), secretCanary) || f.signCalls != 0 {
				t.Fatal("failure signed or leaked", err)
			}
			if (kind == "identity-error" || kind == "wrong-role" || kind == "canceled-before" || kind == "invalid-options") && f.publicCalls != 0 {
				t.Fatal("KMS preceded admission")
			}
		})
	}
}
func TestKMSSyntheticFixedMessageVerificationAndCancellation(t *testing.T) {
	// A synthetic key tests signature verification in isolation. The complete
	// checkKMS path separately pins the actual public key before reaching it.
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x73}, 32))
	for _, kind := range []string{"valid", "nil", "wrong-key", "wrong-algorithm", "short", "bad-signature", "mutated-input", "error", "canceled-before", "canceled-sign", "expired"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			f := &kmsFixture{t: t, key: key}
			switch kind {
			case "nil":
				f.signature = func(*kms.SignOutput) *kms.SignOutput { return nil }
			case "wrong-key":
				f.signature = func(v *kms.SignOutput) *kms.SignOutput { v.KeyId = aws.String(secretCanary); return v }
			case "wrong-algorithm":
				f.signature = func(v *kms.SignOutput) *kms.SignOutput {
					v.SigningAlgorithm = types.SigningAlgorithmSpecEcdsaSha256
					return v
				}
			case "short":
				f.signature = func(v *kms.SignOutput) *kms.SignOutput { v.Signature = v.Signature[:63]; return v }
			case "bad-signature":
				f.signature = func(v *kms.SignOutput) *kms.SignOutput { v.Signature[0] ^= 1; return v }
			case "mutated-input":
				f.mutateInput = true
			case "error":
				f.failSign = true
			case "canceled-before":
				cancel()
			case "canceled-sign":
				f.cancelSign = cancel
			case "expired":
				ctx, cancel = context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
				defer cancel()
			}
			err := kmsSynthetic(ctx, f, key.Public().(ed25519.PublicKey))
			if kind == "valid" {
				if err != nil {
					t.Fatal(err)
				}
			} else if err == nil || strings.Contains(err.Error(), secretCanary) {
				t.Fatal("signature failure admitted or leaked")
			}
			want := 1
			if kind == "canceled-before" || kind == "expired" {
				want = 0
			}
			if f.signCalls != want || f.publicCalls != 0 {
				t.Fatal("unexpected call count")
			}
		})
	}
	// Real pin admission, then a denied Sign: one call only, no partial receipt.
	f := &kmsFixture{t: t, failSign: true}
	out, err := checkKMS(context.Background(), kmsOptions(t, "kms-synthetic"), identityFunc(kmsIdentity), f)
	if err == nil || out.KMS != nil || f.publicCalls != 1 || f.signCalls != 1 || strings.Contains(err.Error(), secretCanary) {
		t.Fatal("failed Sign leaked proof or retried")
	}
}

func TestKMSSDKRequestsUseOneAttemptAndAuthenticatedExchange(t *testing.T) {
	for _, stage := range []string{"exchange", "subject", "metadata", "sign"} {
		t.Run(stage, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "token")
			if err := os.WriteFile(file, []byte(secretCanary), 0600); err != nil {
				t.Fatal(err)
			}
			calls := map[string]int{}
			transport := fakeHTTP(func(r *http.Request) (*http.Response, error) {
				body := ""
				status := 200
				contentType := "text/xml"
				if r.URL.Host == "sts.us-east-2.amazonaws.com" {
					if err := r.ParseForm(); err != nil {
						t.Fatal(err)
					}
					if r.Form.Get("Action") == "AssumeRoleWithWebIdentity" {
						calls["exchange"]++
						subject := "workspace:" + qualificationKMSWorkspace + ":environment:" + qualificationKMSEnvironment + ":service:" + qualificationKMSService
						if stage == "subject" {
							subject = secretCanary
						}
						body = `<AssumeRoleWithWebIdentityResponse><AssumeRoleWithWebIdentityResult><Provider>https://oidc.render.com/` + qualificationKMSWorkspace + `</Provider><Audience>sts.amazonaws.com</Audience><SubjectFromWebIdentityToken>` + subject + `</SubjectFromWebIdentityToken><Credentials><AccessKeyId>canary-access</AccessKeyId><SecretAccessKey>canary-secret</SecretAccessKey><SessionToken>canary-session</SessionToken><Expiration>2099-01-01T00:00:00Z</Expiration></Credentials></AssumeRoleWithWebIdentityResult></AssumeRoleWithWebIdentityResponse>`
						if stage == "exchange" {
							status = 500
							body = `<ErrorResponse><Error><Code>InternalFailure</Code><Message>` + secretCanary + `</Message></Error></ErrorResponse>`
						}
					} else {
						calls["identity"]++
						body = `<GetCallerIdentityResponse><GetCallerIdentityResult><Account>` + account + `</Account><Arn>arn:aws:sts::374315430813:assumed-role/aggro-render-authorizer/fixture</Arn><UserId>FIXTURE:fixture</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>`
					}
				} else if r.URL.Host == "kms.us-east-2.amazonaws.com" {
					contentType = "application/x-amz-json-1.1"
					operation := r.Header.Get("X-Amz-Target")
					calls[operation]++
					if operation == "TrentService.GetPublicKey" && stage == "sign" {
						body = `{"KeyId":"` + qualificationKMSKey + `","KeySpec":"ECC_NIST_EDWARDS25519","KeyUsage":"SIGN_VERIFY","SigningAlgorithms":["ED25519_SHA_512"],"PublicKey":"` + qualificationPublicDER + `"}`
					} else {
						status = 500
						body = `{"__type":"KMSInternalException","message":"` + secretCanary + `"}`
					}
				} else {
					t.Fatal("unexpected endpoint")
				}
				return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": []string{contentType}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			o := kmsOptions(t, "kms-synthetic")
			cfg, _ := oneAttemptConfig(aws.Config{Region: "us-east-2", HTTPClient: transport}, o, file)
			out, err := checkKMS(context.Background(), o, sts.NewFromConfig(cfg), kms.NewFromConfig(cfg))
			if err == nil || out.KMS != nil || strings.Contains(err.Error(), secretCanary) || calls["exchange"] != 1 {
				t.Fatal("SDK failure admitted, retried or leaked", calls, err)
			}
			wantMetadata, wantSign := 0, 0
			if stage == "metadata" || stage == "sign" {
				wantMetadata = 1
			}
			if stage == "sign" {
				wantSign = 1
			}
			if calls["TrentService.GetPublicKey"] != wantMetadata || calls["TrentService.Sign"] != wantSign {
				t.Fatal("KMS requests retried or preceded identity", calls)
			}
		})
	}
}
