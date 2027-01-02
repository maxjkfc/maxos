package claude

import (
	"strings"

	"github.com/shopspring/decimal"
)

// price is what a million tokens cost in USD, in and out. A model whose long prompts cost
// more has the prices of a prompt of more tokens than long in longInput and longOutput.
type price struct {
	input, output         string
	long                  int
	longInput, longOutput string
}

// prices are the list prices of the models that are not retired, as of 2027-01-02: the
// requests of this package use no cache, no batch and no region, which have prices of their
// own. https://platform.claude.com/docs/en/about-claude/pricing
var prices = map[string]price{
	"claude-fable-5-2":  {input: "8", output: "40"},
	"claude-fable-5-1":  {input: "10", output: "50"},
	"claude-fable-5":    {input: "10", output: "50"},
	"claude-opus-5-6":   {input: "4", output: "20"},
	"claude-opus-5-5":   {input: "4", output: "20"},
	"claude-opus-5":     {input: "5", output: "25"},
	"claude-opus-4-8":   {input: "5", output: "25"},
	"claude-opus-4-7":   {input: "5", output: "25"},
	"claude-opus-4-6":   {input: "5", output: "25"},
	"claude-opus-4-5":   {input: "5", output: "25"},
	"claude-sonnet-5-6": {input: "2", output: "10"},
	"claude-sonnet-5-5": {input: "2", output: "10"},
	"claude-sonnet-5":   {input: "2", output: "10"},
	"claude-sonnet-4-6": {input: "3", output: "15"},
	"claude-haiku-5-5":  {input: "0.1", output: "0.5", long: 100_000, longInput: "0.5", longOutput: "2.5"},
	"claude-haiku-4-5":  {input: "1", output: "5"},
}

// Cost is what so many tokens in and out of a model cost by the list price, in USD, and
// whether the price of the model is known here.
func Cost(model string, input, output int) (decimal.Decimal, bool) {
	p, known := prices[model]
	if !known {
		// A model may answer by its name with the day it is of.
		if at := strings.LastIndexByte(model, '-'); at > 0 && isDay(model[at+1:]) {
			p, known = prices[model[:at]]
		}
	}
	if !known {
		return decimal.Decimal{}, false
	}
	in, out := p.input, p.output
	if p.long > 0 && input > p.long {
		in, out = p.longInput, p.longOutput
	}
	cost := decimal.RequireFromString(in).Mul(decimal.NewFromInt(int64(input))).
		Add(decimal.RequireFromString(out).Mul(decimal.NewFromInt(int64(output))))
	return cost.Shift(-6), true
}

// isDay reports whether the text is a day as the names of models have it: YYYYMMDD.
func isDay(text string) bool {
	return len(text) == 8 && strings.Trim(text, "0123456789") == ""
}
