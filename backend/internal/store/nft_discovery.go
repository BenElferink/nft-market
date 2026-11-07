package store

// ordinaryNFTDiscoverySQL excludes confirmed coins from historical discovery,
// without interpreting absent/burned supply as zero or rewriting order economics.
// Arguments are trusted, fixed SQL expressions at call sites, never user input.
func ordinaryNFTDiscoverySQL(body, quantity, assetName string) string {
	q := "COALESCE(" + quantity + "," + body + "->'asset'->>'quantity')"
	// Decimal text comparison avoids casts, overflow and precision loss.
	coin := "(" + q + " ~ '^[0-9]+$' AND (length(ltrim(" + q + ",'0'))>1 OR ltrim(" + q + ",'0') IN ('2','3','4','5','6','7','8','9')))"
	return "(" + body + " ? 'marketOrder' OR COALESCE(" + body + "->>'priceScope','')='order' OR COALESCE(" + body + "->>'offerKind','')='collection' OR (NOT COALESCE(" + coin + ",false) AND COALESCE(left(lower(" + assetName + "),8),'') NOT IN ('000643b0','0014df10','001bc280')))"
}
