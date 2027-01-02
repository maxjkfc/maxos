package claude_test

import (
	"testing"

	"github.com/maxjkfc/maxos/app/finance/adapter/out/claude"
)

func TestACallCostsTheListPriceOfItsModel(t *testing.T) {
	for _, tt := range []struct {
		model         string
		input, output int
		want          string
	}{
		{"claude-sonnet-5-6", 6750, 467, "0.01817"},
		{"claude-opus-5", 1_000_000, 1_000_000, "30"},
		{"claude-haiku-4-5-20251001", 1000, 1000, "0.006"},
		{"claude-haiku-5-5", 100_000, 1000, "0.0105"},
		{"claude-haiku-5-5", 100_001, 1000, "0.0525005"},
		{"claude-sonnet-9", 1000, 1000, ""},
		{"claude-sonnet-5-7", 1000, 1000, ""},
	} {
		got, known := claude.Cost(tt.model, tt.input, tt.output)
		if known != (tt.want != "") || (known && got.String() != tt.want) {
			t.Errorf("%s, %d in and %d out: %s, %v, want %q", tt.model, tt.input, tt.output, got, known, tt.want)
		}
	}
}
