package feeauthorizer

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
)

// AWSKMSAPI is the narrow SDK contract; it is never an HTTP request payload.
// Only the private authorizer may hold a client with these IAM permissions.
type AWSKMSAPI interface {
	GetPublicKey(context.Context, *kms.GetPublicKeyInput, ...func(*kms.Options)) (*kms.GetPublicKeyOutput, error)
	Sign(context.Context, *kms.SignInput, ...func(*kms.Options)) (*kms.SignOutput, error)
}

var awsKeyARN = regexp.MustCompile(`^arn:aws:kms:us-east-2:[0-9]{12}:key/[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

// AWSKMSSigner pins an immutable single-region key ARN and its Cardano key hash.
// RAW means raw input to Ed25519: the message is exactly the 32-byte Cardano body
// hash, without a SHA-512 prehash or a DIGEST/Ed25519ph substitution.
type AWSKMSSigner struct {
	activation config.Activation
	keyARN     string
	public     ed25519.PublicKey
	client     AWSKMSAPI
}

// NewAWSKMSSigner fetches public metadata once at startup; it does not sign.
func NewAWSKMSSigner(ctx context.Context, client AWSKMSAPI, keyARN, pinnedHash string, activation config.Activation) (*AWSKMSSigner, error) {
	if client == nil || !awsKeyARN.MatchString(keyARN) || !cardano.Policy.MatchString(pinnedHash) {
		return nil, errors.New("immutable Ohio KMS key ARN and release authorization key required")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	key, err := client.GetPublicKey(ctx, &kms.GetPublicKeyInput{KeyId: aws.String(keyARN)})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("AWS KMS public key unavailable")
	}
	if key == nil || aws.ToString(key.KeyId) != keyARN || key.KeySpec != types.KeySpecEccNistEdwards25519 || key.KeyUsage != types.KeyUsageTypeSignVerify || !slices.Contains(key.SigningAlgorithms, types.SigningAlgorithmSpecEd25519Sha512) {
		return nil, errors.New("AWS KMS public metadata differs from pinned Ed25519 identity")
	}
	parsed, err := x509.ParsePKIXPublicKey(key.PublicKey)
	if err != nil {
		return nil, errors.New("invalid AWS KMS public key encoding")
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize || cardano.KeyHash(pub) != pinnedHash {
		return nil, errors.New("AWS KMS public key differs from release authorizer")
	}
	return &AWSKMSSigner{activation: activation, keyARN: keyARN, public: append(ed25519.PublicKey(nil), pub...), client: client}, nil
}

func (k *AWSKMSSigner) KeyHash() string { return cardano.KeyHash(k.public) }

func (k *AWSKMSSigner) Sign(ctx context.Context, bodyHash []byte) ([]byte, []byte, error) {
	if err := k.activation.RequireLive(); err != nil {
		return nil, nil, err
	}
	if len(bodyHash) != 32 || len(k.public) != ed25519.PublicKeySize || k.client == nil || !awsKeyARN.MatchString(k.keyARN) {
		return nil, nil, errors.New("invalid AWS KMS Cardano signing context")
	}
	// Retain our own bytes for final verification, including across SDK retries.
	message := append([]byte(nil), bodyHash...)
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	result, err := k.client.Sign(ctx, &kms.SignInput{KeyId: aws.String(k.keyARN), Message: append([]byte(nil), message...), MessageType: types.MessageTypeRaw, SigningAlgorithm: types.SigningAlgorithmSpecEd25519Sha512})
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, errors.New("AWS KMS signing unavailable")
	}
	if result == nil || aws.ToString(result.KeyId) != k.keyARN || result.SigningAlgorithm != types.SigningAlgorithmSpecEd25519Sha512 || len(result.Signature) != ed25519.SignatureSize || !ed25519.Verify(k.public, message, result.Signature) {
		return nil, nil, errors.New("AWS KMS signature identity or integrity verification failed")
	}
	return append([]byte(nil), k.public...), append([]byte(nil), result.Signature...), nil
}
