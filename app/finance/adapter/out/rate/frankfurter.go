// Package rate gets exchange rates from outside.
package rate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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

var _ rate.Source = (*Frankfurter)(nil)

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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.baseURL+"/v2/rates?"+query.Encode(), nil)
	if err != nil {
		return rate.Rate{}, err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return rate.Rate{}, fmt.Errorf("get the rate of %s: %w", currency, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return rate.Rate{}, fmt.Errorf("get the rate of %s: %s", currency, resp.Status)
	}

	var rates []struct {
		Date  string          `json:"date"`
		Base  string          `json:"base"`
		Quote string          `json:"quote"`
		Rate  decimal.Decimal `json:"rate"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&rates); err != nil {
		return rate.Rate{}, fmt.Errorf("read the rate of %s: %w", currency, err)
	}
	for _, r := range rates {
		if r.Base != currency || r.Quote != "TWD" {
			continue
		}
		on, err := time.Parse(time.DateOnly, r.Date)
		if err != nil {
			return rate.Rate{}, fmt.Errorf("read the day of the rate of %s: %w", currency, err)
		}
		if !r.Rate.IsPositive() {
			return rate.Rate{}, fmt.Errorf("the rate of %s is %s", currency, r.Rate)
		}
		return rate.Rate{Value: r.Rate, On: on}, nil
	}
	return rate.Rate{}, fmt.Errorf("%w of %s on %s", rate.ErrNotFound, currency, day.Format(time.DateOnly))
}
