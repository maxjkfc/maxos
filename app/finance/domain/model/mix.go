package model

import (
	"errors"
	"fmt"

	"github.com/shopspring/decimal"
)

// MixClass is a sort of thing that the net worth is made of.
type MixClass string

// The sorts of thing, in the order they are listed: the base currency, the other currencies,
// and what is neither.
const (
	MixBase    MixClass = "base"
	MixForeign MixClass = "foreign"
	MixCrypto  MixClass = "crypto"
	MixStock   MixClass = "stock"
	MixFund    MixClass = "fund"
)

// MixClasses are all of them.
var MixClasses = []MixClass{MixBase, MixForeign, MixCrypto, MixStock, MixFund}

var (
	// ErrMixClassUnknown is returned for a sort of thing that the net worth is not made of.
	ErrMixClassUnknown = errors.New("the net worth is made of no such sort of thing")
	// ErrMixShareOutOfRange is returned for a share that is below nothing, or has more than
	// one decimal place.
	ErrMixShareOutOfRange = errors.New("a share is 0 or more, with at most one decimal place")
	// ErrMixNotWhole is returned for shares that do not add up to a hundred.
	ErrMixNotWhole = errors.New("the shares must add up to 100")
	// ErrMixBandOutOfRange is returned for a band that is not above nothing, is above a
	// hundred, or has more than one decimal place.
	ErrMixBandOutOfRange = errors.New("a band is above 0 and at most 100, with at most one decimal place")
)

// RebalanceBand is how many hundredths of the net worth a sort of thing is away from what is
// wanted of it before that is pointed out, when the owner has said no other.
var RebalanceBand = decimal.NewFromInt(5)

// NewRebalanceBand returns the band that the owner said, or RebalanceBand for none.
func NewRebalanceBand(band *decimal.Decimal) (decimal.Decimal, error) {
	if band == nil {
		return RebalanceBand, nil
	}
	if !band.IsPositive() || band.GreaterThan(decimal.NewFromInt(100)) || !band.Equal(band.Round(1)) {
		return decimal.Decimal{}, fmt.Errorf("%w, not %s", ErrMixBandOutOfRange, band)
	}
	return *band, nil
}

// TargetMix is how many hundredths of the net worth the owner wants each sort of thing to be.
// They add up to a hundred, and a sort that has none is wanted to be nothing.
type TargetMix map[MixClass]decimal.Decimal

// NewTargetMix returns the mix of the shares, without those of nothing.
func NewTargetMix(shares map[MixClass]decimal.Decimal) (TargetMix, error) {
	mix := make(TargetMix, len(shares))
	var whole decimal.Decimal
	for class, share := range shares {
		switch {
		case !class.valid():
			return nil, fmt.Errorf("%w: %s", ErrMixClassUnknown, class)
		case share.IsNegative() || !share.Equal(share.Round(1)):
			return nil, fmt.Errorf("%w: %s of %s", ErrMixShareOutOfRange, share, class)
		case share.IsPositive():
			mix[class] = share
			whole = whole.Add(share)
		}
	}
	if !whole.Equal(decimal.NewFromInt(100)) {
		return nil, fmt.Errorf("%w, not %s", ErrMixNotWhole, whole)
	}
	return mix, nil
}

func (c MixClass) valid() bool {
	for _, known := range MixClasses {
		if c == known {
			return true
		}
	}
	return false
}

// MixShare is a sort of thing: what is wanted of it, and what there is.
type MixShare struct {
	Class MixClass
	// Target is how many hundredths of the net worth are wanted, and Value what there is.
	Target, Value decimal.Decimal
	// Percent is how many hundredths of the net worth Value is, to one place. TargetValue is
	// what Target comes to, and Move what has to be added to Value to make it that: below
	// nothing for what is to be taken away. All three are nil when the net worth is not above
	// nothing, of which no share says anything.
	Percent, TargetValue, Move *decimal.Decimal
	// Off tells that Value is the band given to Compare, in hundredths of the net worth, or more away from what
	// Target comes to, by what they are before any rounding.
	Off bool
}

// Compare sets what is wanted beside the values of the sorts of thing, which add up to the
// net worth. It lists the sorts that something is wanted of or that there is something of,
// in the order of MixClasses. The values that are wanted are rounded to the places and add
// up to the net worth. A sort that is band hundredths of the net worth or more away from what
// is wanted of it is Off.
func (m TargetMix) Compare(values map[MixClass]decimal.Decimal, worth decimal.Decimal, places int32, band decimal.Decimal) []MixShare {
	var shares []MixShare
	for _, class := range MixClasses {
		if s := (MixShare{Class: class, Target: m[class], Value: values[class]}); !s.Target.IsZero() || !s.Value.IsZero() {
			shares = append(shares, s)
		}
	}
	if !worth.IsPositive() {
		return shares
	}
	wanted := make([]decimal.Decimal, len(shares))
	for i, s := range shares {
		wanted[i] = worth.Mul(s.Target).Shift(-2).Round(places)
	}
	SettleParts(worth, wanted)
	for i := range shares {
		s := &shares[i]
		percent, _ := PercentOf(s.Value, worth)
		s.Percent, s.TargetValue, s.Move = &percent, &wanted[i], new(wanted[i].Sub(s.Value))
		s.Off = s.Value.Shift(2).Sub(s.Target.Mul(worth)).Abs().GreaterThanOrEqual(band.Mul(worth))
	}
	return shares
}
