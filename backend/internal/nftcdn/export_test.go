package nftcdn

// SignFingerprint lets the external live test sign a known fingerprint.
func (s *Signer) SignFingerprint(fingerprint, path, query string) string {
	return s.sign(fingerprint, path, query)
}
