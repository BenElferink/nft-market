package loadqualification

import (
	"context"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/testdb"
)

func TestFreshBaselineSQLAPIQualification(t *testing.T) {
	for _, name := range []Fixture{SmokeFixture, VolumeFixture, SkewedFixture, MixedFixture} {
		t.Run(string(name), func(t *testing.T) {
			p := testdb.Open(t)
			report := RunFixture(context.Background(), p, name)
			if !report.LocalExecutionPassed || !report.OriginalClaimGuardsTested || !report.EconomicInvariantsUnchanged || report.TargetProfilesQualified {
				t.Fatalf("fixture %s: passed=%v code=%s claims=%v economics=%v trace=%+v", name, report.LocalExecutionPassed, report.FailureCode, report.OriginalClaimGuardsTested, report.EconomicInvariantsUnchanged, report.ActualAPISQLProfile)
			}
		})
	}
}
