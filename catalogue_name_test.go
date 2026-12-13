package tau_test

import (
	"slices"
	"testing"
)

func TestCatalogueNameIDs(t *testing.T) {
	valid := map[string]bool{"FA1": true, "FA10": true, "FT13": true, "FT18": true, "FT19": true}
	for _, tc := range []struct {
		name string
		want []string
	}{
		{"TestFA1", []string{"FA1"}},
		{"TestFA10AnswerCopy", []string{"FA10"}},
		{"TestFA10_AnswerCopy", []string{"FA10"}},
		{"TestFT13FT18FT19MetricsPins", []string{"FT13", "FT18", "FT19"}},
		{"TestFA1SuffixFA10", []string{"FA1"}},
		{"TestFA1_FA10", []string{"FA1"}},
		{"TestFA10FT18", []string{"FA10", "FT18"}},
		{"TestUnrelatedFA1", nil},
		{"HelperFA1", nil},
		{"TestFA1suffix", nil},
		{"TestFA100", nil},
		{"TestFA10FT180MetricsPins", nil},
		{"TestFA1FA10suffix", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := catalogueNameIDs(tc.name, valid); !slices.Equal(got, tc.want) {
				t.Errorf("IDs = %v; want %v", got, tc.want)
			}
		})
	}
}
