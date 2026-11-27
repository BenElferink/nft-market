package main

import "testing"

func TestVenueBackfillArgumentsAcceptResumeWithTheSameBounds(t *testing.T) {
	bounds := []string{"--min-sales", "800", "--max-sales", "1200", "--min-ada", "5800000", "--max-ada", "8600000"}
	fresh, err := parseVenueBackfillArguments(append([]string{"spacebudz"}, bounds...))
	if err != nil || fresh.Resume || fresh.MinSales != 800 || fresh.MaxLovelace != "8600000000000" {
		t.Fatal("fresh arming", fresh, err)
	}
	resumed, err := parseVenueBackfillArguments(append([]string{"spacebudz", "--resume"}, bounds...))
	if err != nil || !resumed.Resume || resumed.MinSales != 800 || resumed.MaxSales != 1200 || resumed.MinLovelace != "5800000000000" {
		t.Fatal("resume arming", resumed, err)
	}
	// --resume never relaxes the bounds: they stay required and checked.
	for _, args := range [][]string{{"spacebudz", "--resume"}, {"spacebudz", "--resume", "--min-sales", "900", "--max-sales", "800", "--min-ada", "1", "--max-ada", "2"}, {"spacebudz", "--resume=maybe"}} {
		if _, err := parseVenueBackfillArguments(args); err == nil {
			t.Fatal("accepted", args)
		}
	}
}
