// SPDX-License-Identifier: Apache-2.0

package workloads

import (
	"regexp"
	"testing"
)

func TestWorkloadsDeterminismAndNaming(t *testing.T) {
	t.Parallel()
	procSuffix := regexp.MustCompile(`-[0-9]+$`)
	if len(PortfolioFamilyVariants) != 12 {
		t.Fatalf("PortfolioFamilyVariants has %d families, want 12", len(PortfolioFamilyVariants))
	}
	for family, variants := range PortfolioFamilyVariants {
		if len(variants) == 0 {
			t.Errorf("family %s has no variants", family)
		}
		for _, v := range variants {
			if procSuffix.MatchString(v) {
				t.Errorf("family %s variant %q matches GOMAXPROCS suffix -<digits>", family, v)
			}
		}
	}
	if got := F11ScanLiteral(64); len(got) != 64 {
		t.Fatalf("F11ScanLiteral(64) len = %d, want 64", len(got))
	}
	if err := VerifyDecimalF9Row("exp", 16); err != nil {
		t.Fatalf("VerifyDecimalF9Row(exp, 16): %v", err)
	}
}
