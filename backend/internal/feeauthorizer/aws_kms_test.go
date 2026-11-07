package feeauthorizer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
)

const syntheticAWSKeyARN = "arn:aws:kms:us-east-2:111122223333:key/1234abcd-12ab-34cd-56ef-1234567890ab"

type fakeAWSKMS struct {
	key                    ed25519.PrivateKey
	publicCalls, signCalls int
	publicChange           func(*kms.GetPublicKeyOutput) (*kms.GetPublicKeyOutput, error)
	signChange             func(*kms.SignInput, *kms.SignOutput) (*kms.SignOutput, error)
	t                      *testing.T
}

func newFakeAWSKMS(t *testing.T) *fakeAWSKMS {
	return &fakeAWSKMS{key: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x61}, 32)), t: t}
}
func (f *fakeAWSKMS) hash() string { return cardano.KeyHash(f.key.Public().(ed25519.PublicKey)) }
func (f *fakeAWSKMS) GetPublicKey(ctx context.Context, in *kms.GetPublicKeyInput, _ ...func(*kms.Options)) (*kms.GetPublicKeyOutput, error) {
	f.publicCalls++
	if aws.ToString(in.KeyId) != syntheticAWSKeyARN {
		f.t.Fatal("key identity changed")
	}
	if _, ok := ctx.Deadline(); !ok {
		f.t.Fatal("unbounded KMS public-key request")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKIXPublicKey(f.key.Public())
	if err != nil {
		f.t.Fatal(err)
	}
	out := &kms.GetPublicKeyOutput{KeyId: aws.String(syntheticAWSKeyARN), PublicKey: der, KeyUsage: types.KeyUsageTypeSignVerify, KeySpec: types.KeySpecEccNistEdwards25519, SigningAlgorithms: []types.SigningAlgorithmSpec{types.SigningAlgorithmSpecEd25519Sha512}}
	if f.publicChange != nil {
		return f.publicChange(out)
	}
	return out, nil
}
func (f *fakeAWSKMS) Sign(ctx context.Context, in *kms.SignInput, _ ...func(*kms.Options)) (*kms.SignOutput, error) {
	f.signCalls++
	if aws.ToString(in.KeyId) != syntheticAWSKeyARN || in.MessageType != types.MessageTypeRaw || in.SigningAlgorithm != types.SigningAlgorithmSpecEd25519Sha512 || len(in.Message) != 32 {
		f.t.Fatal("wrong key, algorithm, type or message length")
	}
	if _, ok := ctx.Deadline(); !ok {
		f.t.Fatal("unbounded KMS signing request")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := &kms.SignOutput{KeyId: aws.String(syntheticAWSKeyARN), SigningAlgorithm: types.SigningAlgorithmSpecEd25519Sha512, Signature: ed25519.Sign(f.key, in.Message)}
	if f.signChange != nil {
		return f.signChange(in, out)
	}
	return out, nil
}

func TestAWSKMSRawEd25519AdapterContractAndDefensiveCopies(t *testing.T) {
	f := newFakeAWSKMS(t)
	s, err := NewAWSKMSSigner(context.Background(), f, syntheticAWSKeyARN, f.hash(), config.Activation{MarketIsLive: true})
	if err != nil {
		t.Fatal(err)
	}
	message := bytes.Repeat([]byte{0x42}, 32)
	for attempt := 0; attempt < 2; attempt++ {
		pub, sig, err := s.Sign(context.Background(), message)
		if err != nil || !ed25519.Verify(pub, message, sig) || s.KeyHash() != f.hash() {
			t.Fatalf("raw Ed25519 contract failed: %v", err)
		}
		pub[0] ^= 1
		sig[0] ^= 1
	}
	if f.publicCalls != 1 || f.signCalls != 2 {
		t.Fatal("startup metadata was re-fetched or signing repeated")
	}
}

func TestAWSKMSStartupRejectsUnpinnedMetadata(t *testing.T) {
	for _, mode := range []string{"wrong-arn", "wrong-key-spec", "wrong-usage", "only-prehash", "bad-der", "wrong-public-key", "nil-response", "upstream-error"} {
		t.Run(mode, func(t *testing.T) {
			f := newFakeAWSKMS(t)
			f.publicChange = func(out *kms.GetPublicKeyOutput) (*kms.GetPublicKeyOutput, error) {
				switch mode {
				case "wrong-arn":
					out.KeyId = aws.String(strings.Replace(syntheticAWSKeyARN, "111122223333", "444455556666", 1))
				case "wrong-key-spec":
					out.KeySpec = types.KeySpecEccNistP256
				case "wrong-usage":
					out.KeyUsage = types.KeyUsageTypeEncryptDecrypt
				case "only-prehash":
					out.SigningAlgorithms = []types.SigningAlgorithmSpec{types.SigningAlgorithmSpecEd25519PhSha512}
				case "bad-der":
					out.PublicKey = []byte{0}
				case "wrong-public-key":
					out.PublicKey, _ = x509.MarshalPKIXPublicKey(ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x62}, 32)).Public())
				case "nil-response":
					return nil, nil
				case "upstream-error":
					return nil, errors.New("synthetic private detail")
				}
				return out, nil
			}
			signer, err := NewAWSKMSSigner(context.Background(), f, syntheticAWSKeyARN, f.hash(), config.Activation{MarketIsLive: true})
			if err == nil || signer != nil || strings.Contains(err.Error(), "synthetic private detail") || f.signCalls != 0 {
				t.Fatalf("invalid metadata accepted or leaked: %v", err)
			}
		})
	}
}

func TestAWSKMSRejectsAliasesOtherRegionsAndMalformedPinsBeforeIO(t *testing.T) {
	for _, arn := range []string{"alias/authorizer", strings.Replace(syntheticAWSKeyARN, ":key/", ":alias/", 1), strings.Replace(syntheticAWSKeyARN, "us-east-2", "us-east-1", 1), strings.Replace(syntheticAWSKeyARN, ":aws:", ":aws-cn:", 1), "1234abcd-12ab-34cd-56ef-1234567890ab"} {
		f := newFakeAWSKMS(t)
		if _, err := NewAWSKMSSigner(context.Background(), f, arn, f.hash(), config.Activation{}); err == nil || f.publicCalls != 0 {
			t.Fatal("unpinned key reached KMS")
		}
	}
	f := newFakeAWSKMS(t)
	if _, err := NewAWSKMSSigner(context.Background(), f, syntheticAWSKeyARN, "invalid", config.Activation{}); err == nil || f.publicCalls != 0 {
		t.Fatal("malformed hash reached KMS")
	}
}

func TestAWSKMSActivationAndInvalidBodyNeverSign(t *testing.T) {
	f := newFakeAWSKMS(t)
	s, err := NewAWSKMSSigner(context.Background(), f, syntheticAWSKeyARN, f.hash(), config.Activation{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Sign(context.Background(), make([]byte, 32)); !errors.Is(err, config.ErrMarketInactive) || f.signCalls != 0 {
		t.Fatal("inactive signer called KMS")
	}
	s.activation.MarketIsLive = true
	for _, length := range []int{0, 31, 33, 64} {
		if _, _, err = s.Sign(context.Background(), make([]byte, length)); err == nil || f.signCalls != 0 {
			t.Fatal("invalid body called KMS")
		}
	}
}

func TestAWSKMSRejectsUnverifiedOrChangedSignatures(t *testing.T) {
	for _, mode := range []string{"wrong-arn", "wrong-algorithm", "wrong-signature", "wrong-length", "input-mutated", "nil-response", "upstream-error"} {
		t.Run(mode, func(t *testing.T) {
			f := newFakeAWSKMS(t)
			f.signChange = func(in *kms.SignInput, out *kms.SignOutput) (*kms.SignOutput, error) {
				switch mode {
				case "wrong-arn":
					out.KeyId = aws.String("alias/authorizer")
				case "wrong-algorithm":
					out.SigningAlgorithm = types.SigningAlgorithmSpecEd25519PhSha512
				case "wrong-signature":
					out.Signature[0] ^= 1
				case "wrong-length":
					out.Signature = out.Signature[:63]
				case "input-mutated":
					in.Message[0] ^= 1
					out.Signature = ed25519.Sign(f.key, in.Message)
				case "nil-response":
					return nil, nil
				case "upstream-error":
					return nil, errors.New("synthetic private detail")
				}
				return out, nil
			}
			s, err := NewAWSKMSSigner(context.Background(), f, syntheticAWSKeyARN, f.hash(), config.Activation{MarketIsLive: true})
			if err != nil {
				t.Fatal(err)
			}
			message := bytes.Repeat([]byte{0x42}, 32)
			pub, sig, err := s.Sign(context.Background(), message)
			if err == nil || pub != nil || sig != nil || strings.Contains(err.Error(), "synthetic private detail") || message[0] != 0x42 {
				t.Fatalf("unsafe signature or mutation accepted: %v", err)
			}
		})
	}
}

func TestAWSKMSCancellationDoesNotReturnAuthority(t *testing.T) {
	f := newFakeAWSKMS(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewAWSKMSSigner(ctx, f, syntheticAWSKeyARN, f.hash(), config.Activation{MarketIsLive: true}); !errors.Is(err, context.Canceled) {
		t.Fatalf("startup cancellation lost: %v", err)
	}
	s, err := NewAWSKMSSigner(context.Background(), f, syntheticAWSKeyARN, f.hash(), config.Activation{MarketIsLive: true})
	if err != nil {
		t.Fatal(err)
	}
	pub, sig, err := s.Sign(ctx, make([]byte, 32))
	if !errors.Is(err, context.Canceled) || pub != nil || sig != nil {
		t.Fatalf("signing cancellation lost: %v", err)
	}
}
