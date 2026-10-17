package config

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"golang.org/x/crypto/blake2b"
)

const BadFoxPolicy = "8804474d85430846883b804375b26b17c563df2338ea9b46652c3164"
const BadFoxNativeScript = "8201828200581ccb31a27522a7f0ffa7b787805de044b2d0b0583edf65f55ae800245682051a08971e93"
const BadFoxCutoff int64 = 144121491

type BenefitCategory struct {
	ID                     string `json:"id"`
	PolicyID               string `json:"policyId"`
	Title                  string `json:"title"`
	NativeScript           string `json:"nativeScript"`
	SingleDiscountLovelace string `json:"singleDiscountLovelace"`
	BatchDiscountLovelace  string `json:"batchDiscountLovelace"`
	MintCutoffSlot         int64  `json:"mintCutoffSlot"`
}
type Benefits struct {
	Network    string            `json:"network"`
	Version    string            `json:"version"`
	Categories []BenefitCategory `json:"categories"`
}

// HolderBenefits is a pinned release configuration; there is deliberately no
// environment variable which can add policies or override the mint boundary.
func HolderBenefits(network string) Benefits {
	b := Benefits{Network: network, Categories: []BenefitCategory{}}
	if network == "mainnet" {
		b.Categories = append(b.Categories, BenefitCategory{ID: "bad-fox-3d", PolicyID: BadFoxPolicy, Title: "Bad Fox 3D", NativeScript: BadFoxNativeScript, MintCutoffSlot: BadFoxCutoff, SingleDiscountLovelace: "1000000", BatchDiscountLovelace: "5000000"})
	}
	b.Version = b.Fingerprint()
	return b
}
func (b Benefits) Fingerprint() string {
	b.Version = ""
	raw, _ := json.Marshal(b)
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}
func (b Benefits) Validate() error {
	if b.Network != "mainnet" && b.Network != "preview" && b.Network != "preprod" {
		return errors.New("invalid benefits network")
	}
	if len(b.Categories) > 2 || len(b.Version) != 64 || b.Version != b.Fingerprint() {
		return errors.New("invalid benefits configuration")
	}
	ids, policies := map[string]bool{}, map[string]bool{}
	for _, c := range b.Categories {
		raw, e := hex.DecodeString(c.NativeScript)
		h, _ := blake2b.New(28, nil)
		h.Write([]byte{0})
		h.Write(raw)
		if e != nil || len(raw) == 0 || c.ID == "" || c.SingleDiscountLovelace != "1000000" || c.BatchDiscountLovelace != "5000000" || ids[c.ID] || policies[c.PolicyID] || c.MintCutoffSlot <= 0 || hex.EncodeToString(h.Sum(nil)) != c.PolicyID {
			return errors.New("invalid or duplicate holder policy")
		}
		ids[c.ID] = true
		policies[c.PolicyID] = true
	}
	return nil
}
