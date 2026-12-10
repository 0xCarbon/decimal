// SPDX-License-Identifier: Apache-2.0

package benchmarks

import (
	"testing"

	decimal "github.com/0xCarbon/decimal"
	"github.com/0xCarbon/decimal/benchmarks/workloads"
)

func f4ExpectedFixed2dp(input string) string    { return workloads.F4ExpectedFixed2dp(input) }
func f4ExpectedScientific3(input string) string { return workloads.F4ExpectedScientific3(input) }

func TestF4IndependentRoundingOracle(t *testing.T) {
	t.Run("fixed2dp", func(t *testing.T) {
		for _, tc := range []struct{ input, want string }{
			{"1.005", "1.00"},
			{"1.015", "1.02"},
			{"-1.005", "-1.00"},
			{"-1.015", "-1.02"},
			{"9.995", "10.00"},
			{"0.004", "0.00"},
			{"-0.004", "0.00"},
		} {
			got := f4ExpectedFixed2dp(tc.input)
			if got != tc.want {
				t.Errorf("fixed2dp(%q) = %q, want %q", tc.input, got, tc.want)
			}
		}
	})
	t.Run("scientific3", func(t *testing.T) {
		for _, tc := range []struct{ input, want string }{
			{"1234.5", "1.23E+3"},
			{"9.995", "1.00E+1"},
			{"-9.995", "-1.00E+1"},
			{"1.245", "1.24E+0"},
			{"0.00012345", "1.23E-4"},
			{"0", "0.00E+0"},
			{"-0", "0.00E+0"},
		} {
			got := f4ExpectedScientific3(tc.input)
			if got != tc.want {
				t.Errorf("scientific3(%q) = %q, want %q", tc.input, got, tc.want)
			}
		}
	})
}

func TestF4PortfolioUsesPublicDisplay(t *testing.T) {
	for _, tc := range []struct {
		variant, input, want string
	}{
		{"fixed2dp", "1.005", f4ExpectedFixed2dp("1.005")},
		{"scientific", "9.995", f4ExpectedScientific3("9.995")},
	} {
		value, err := decimal.Parse(tc.input)
		if err != nil {
			t.Fatal(err)
		}
		got, err := workloads.F4FormatValue(tc.variant, value)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("F4 %s(%q) = %q, want %q", tc.variant, tc.input, got, tc.want)
		}
	}
}
