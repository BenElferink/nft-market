package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"slices"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/benelferink/nft-market/backend/internal/cardano"
)

// These are reviewed public identities, never environment-selected signing inputs.
const qualificationKMSKey = "arn:aws:kms:us-east-2:374315430813:key/97585b0b-2fc8-4d4d-9d5b-c6aed7155577"
const qualificationKMSHash = "9876254cba8a417a6ee887655468e945743adf4f3eeee12687fd0a7b"
const qualificationKMSRole = "arn:aws:iam::374315430813:role/aggro-render-authorizer"
const qualificationKMSService = "srv-dbj305m7bikc73e9c8cg"
const qualificationKMSWorkspace = "tea-dbiu4c2jnfac73bkd3n0"
const qualificationKMSEnvironment = "evm-dbiv2bajnfac73bmtu50"
const kmsChallengeID = "aggro.runtimecheck.kms.synthetic.v1"

// New qualification fixture, not a reproduction of the historical root probe.
// No wallet body, caller-supplied message, file or arbitrary digest is accepted.
func kmsChallenge() [32]byte {
	return sha256.Sum256([]byte("aggro.native-acceptance.kms.v1\x00synthetic-nontransaction-fixture\n"))
}

const stageKMSMetadata diagnosticStage = "kms_metadata"
const stageKMSSynthetic diagnosticStage = "kms_synthetic"

type kmsClient interface {
	GetPublicKey(context.Context, *kms.GetPublicKeyInput, ...func(*kms.Options)) (*kms.GetPublicKeyOutput, error)
	Sign(context.Context, *kms.SignInput, ...func(*kms.Options)) (*kms.SignOutput, error)
}

type kmsEvidence struct {
	KeyARN                     string `json:"keyArn"`
	PublicKeyHash              string `json:"publicKeyHash"`
	MetadataVerified           bool   `json:"metadataVerified"`
	ChallengeID                string `json:"challengeId,omitempty"`
	SyntheticSignatureVerified bool   `json:"syntheticSignatureVerified"`
	AlteredMessageRejected     bool   `json:"alteredMessageRejected"`
	MarketIsLive               bool   `json:"marketIsLive"`
}

func kmsTarget(o options) bool {
	return (o.Mode == "kms-metadata" || o.Mode == "kms-synthetic") && o.Account == account && o.RoleARN == qualificationKMSRole && o.ServiceID == qualificationKMSService && o.WorkspaceID == qualificationKMSWorkspace && o.EnvironmentID == qualificationKMSEnvironment && o.Scope == "" && o.Bucket == "" && o.Prefix == ""
}

func checkKMS(ctx context.Context, o options, identity identityClient, client kmsClient) (result, error) {
	if !kmsTarget(o) || client == nil {
		return result{}, diagnostic(stageArguments, "invalid")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// STS caller admission (and authenticated exchange in the SDK config) precedes
	// every KMS operation. Application signer/release/activation code is not used.
	out, err := check(ctx, o, identity, nil)
	if err != nil {
		return result{}, err
	}
	pub, err := kmsPublicKey(ctx, client)
	if err != nil {
		return result{}, err
	}
	evidence := &kmsEvidence{KeyARN: qualificationKMSKey, PublicKeyHash: qualificationKMSHash, MetadataVerified: true}
	if o.Mode == "kms-synthetic" {
		if err = kmsSynthetic(ctx, client, pub); err != nil {
			return result{}, err
		}
		evidence.ChallengeID = kmsChallengeID
		evidence.SyntheticSignatureVerified = true
		evidence.AlteredMessageRejected = true
	}
	if err = ctx.Err(); err != nil {
		return result{}, classifyFailure(stageKMSMetadata, err)
	}
	out.KMS = evidence
	return out, nil
}

func kmsPublicKey(ctx context.Context, client kmsClient) (ed25519.PublicKey, error) {
	if err := ctx.Err(); err != nil {
		return nil, classifyFailure(stageKMSMetadata, err)
	}
	key, err := client.GetPublicKey(ctx, &kms.GetPublicKeyInput{KeyId: aws.String(qualificationKMSKey)})
	if ctx.Err() != nil {
		return nil, classifyFailure(stageKMSMetadata, ctx.Err())
	}
	if err != nil {
		return nil, classifyFailure(stageKMSMetadata, err)
	}
	if key == nil || aws.ToString(key.KeyId) != qualificationKMSKey || key.KeyUsage != types.KeyUsageTypeSignVerify || key.KeySpec != types.KeySpecEccNistEdwards25519 || !slices.Contains(key.SigningAlgorithms, types.SigningAlgorithmSpecEd25519Sha512) {
		return nil, diagnostic(stageKMSMetadata, "identity_mismatch")
	}
	// Exact DER length bounds parsing and rejects unrelated public-key encodings.
	if len(key.PublicKey) != 44 {
		return nil, diagnostic(stageKMSMetadata, "public_key_invalid")
	}
	decoded, err := x509.ParsePKIXPublicKey(key.PublicKey)
	if err != nil {
		return nil, diagnostic(stageKMSMetadata, "public_key_invalid")
	}
	pub, ok := decoded.(ed25519.PublicKey)
	if !ok || len(pub) != ed25519.PublicKeySize || cardano.KeyHash(pub) != qualificationKMSHash {
		return nil, diagnostic(stageKMSMetadata, "public_key_mismatch")
	}
	return append(ed25519.PublicKey(nil), pub...), nil
}

// Only checkKMS calls this in production, after identity and exact public-key pin
// admission. Its sole message is derived here; no input can select signed bytes.
func kmsSynthetic(ctx context.Context, client kmsClient, pub ed25519.PublicKey) error {
	if err := ctx.Err(); err != nil {
		return classifyFailure(stageKMSSynthetic, err)
	}
	if len(pub) != ed25519.PublicKeySize {
		return diagnostic(stageKMSSynthetic, "public_key_invalid")
	}
	challenge := kmsChallenge()
	message := append([]byte(nil), challenge[:]...)
	signed, err := client.Sign(ctx, &kms.SignInput{KeyId: aws.String(qualificationKMSKey), Message: message, MessageType: types.MessageTypeRaw, SigningAlgorithm: types.SigningAlgorithmSpecEd25519Sha512})
	if ctx.Err() != nil {
		return classifyFailure(stageKMSSynthetic, ctx.Err())
	}
	if err != nil {
		return classifyFailure(stageKMSSynthetic, err)
	}
	if signed == nil || aws.ToString(signed.KeyId) != qualificationKMSKey || signed.SigningAlgorithm != types.SigningAlgorithmSpecEd25519Sha512 || len(signed.Signature) != ed25519.SignatureSize || !ed25519.Verify(pub, challenge[:], signed.Signature) {
		return diagnostic(stageKMSSynthetic, "signature_invalid")
	}
	altered := challenge
	altered[0] ^= 1
	if ed25519.Verify(pub, altered[:], signed.Signature) {
		return diagnostic(stageKMSSynthetic, "altered_message_accepted")
	}
	return nil
}
