// Package rate gets exchange rates from outside.
package rate

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

// FrankfurterURL is the public Frankfurter API, which needs no key. All it is told is a
// currency and a day.
const FrankfurterURL = "https://api.frankfurter.dev"

const (
	fetchTimeout = 5 * time.Second
	maxBody      = 1 << 20
)

// Frankfurter implements rate.Source with the rates of the central bank of Taiwan
// (provider CBC: the closing rates of the interbank market), as the Frankfurter API
// republishes them.
type Frankfurter struct {
	baseURL string
	client  *http.Client
}

var (
	_ rate.Source  = (*Frankfurter)(nil)
	_ rate.History = (*Frankfurter)(nil)
)

// NewFrankfurter returns a source that asks the API at baseURL.
func NewFrankfurter(baseURL string) *Frankfurter {
	return &Frankfurter{baseURL: baseURL, client: &http.Client{Timeout: fetchTimeout}}
}

// Rate asks for the rate of the day. The API answers a day that has none, such as a
// Sunday, with the last one before it, and a day it knows nothing of with an empty list.
func (f *Frankfurter) Rate(ctx context.Context, currency string, day time.Time) (rate.Rate, error) {
	query := url.Values{
		"date":      {day.Format(time.DateOnly)},
		"base":      {currency},
		"quotes":    {"TWD"},
		"providers": {"CBC"},
	}
	var rates []bankRate
	if err := getJSON(ctx, f.client, f.baseURL+"/v2/rates?"+query.Encode(), &rates); err != nil {
		return rate.Rate{}, fmt.Errorf("get the rate of %s: %w", currency, err)
	}
	for _, r := range rates {
		if r.Base != currency || r.Quote != "TWD" {
			continue
		}
		parsed, err := r.parse()
		if err != nil {
			return rate.Rate{}, fmt.Errorf("read the rate of %s: %w", currency, err)
		}
		return parsed, nil
	}
	return rate.Rate{}, fmt.Errorf("%w of %s on %s", rate.ErrNotFound, currency, day.Format(time.DateOnly))
}

// bankRate is a rate as the API writes it.
type bankRate struct {
	Date  string          `json:"date"`
	Base  string          `json:"base"`
	Quote string          `json:"quote"`
	Rate  decimal.Decimal `json:"rate"`
}

func (r bankRate) parse() (rate.Rate, error) {
	on, err := time.Parse(time.DateOnly, r.Date)
	if err != nil {
		return rate.Rate{}, err
	}
	if !r.Rate.IsPositive() {
		return rate.Rate{}, fmt.Errorf("the rate of %s is %s", r.Date, r.Rate)
	}
	return rate.Rate{Value: r.Rate, On: on}, nil
}
