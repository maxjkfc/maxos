package rate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

// YahooURL is the chart data that the pages of Yahoo Finance read, which needs no key. It is not
// a published API and may change without notice: then stocks have no prices, and nothing else is
// the matter. All it is told is the code of an instrument and a day.
const YahooURL = "https://query1.finance.yahoo.com"

const (
	// maxChart is the size of the longest answer that is read: thirty years of days are less.
	maxChart = 8 << 20
	// farAhead is the end of every range that is asked for, 2100-01-01: the prices of a day are
	// adjusted by all the splits since, so all of those have to be in the answer.
	farAhead = 4102444800
	// stockPlaces is how many places a price has once the splits are taken out of it, which
	// leaves the noise of a division in the places after.
	stockPlaces = 4
)

// Yahoo has the daily closes of the stocks and the funds that are traded on an exchange.
type Yahoo struct {
	baseURL string
	client  *http.Client
}

// NewYahoo returns a source that asks the API at baseURL.
func NewYahoo(baseURL string) *Yahoo {
	return &Yahoo{baseURL: baseURL, client: &http.Client{Timeout: fetchTimeout}}
}

// chart is the answer. Close has null for a day without one.
type chart struct {
	Chart struct {
		Result []struct {
			Meta struct {
				Currency  string `json:"currency"`
				GMTOffset int64  `json:"gmtoffset"`
			} `json:"meta"`
			Timestamp  []int64 `json:"timestamp"`
			Indicators struct {
				Quote []struct {
					Close []*decimal.Decimal `json:"close"`
				} `json:"quote"`
				Adjusted []struct {
					Close []*decimal.Decimal `json:"adjclose"`
				} `json:"adjclose"`
			} `json:"indicators"`
			Events struct {
				Splits map[string]split `json:"splits"`
			} `json:"events"`
		} `json:"result"`
	} `json:"chart"`
}

type split struct {
	Date        int64           `json:"date"`
	Numerator   decimal.Decimal `json:"numerator"`
	Denominator decimal.Decimal `json:"denominator"`
}

var classShare = regexp.MustCompile(`^([A-Z]+)\.([A-Z])$`)

// symbolsOf are what the code may be called there, the likeliest first: a code of Taiwan is of
// the stock exchange or of the OTC market, which the code does not tell. A letter after a point is
// an exchange, as in VOD.L, or a class of shares, which is written BRK-B there.
func symbolsOf(code string) []string {
	if model.IsTaiwanCode(code) {
		return []string{code + ".TW", code + ".TWO"}
	}
	if class := classShare.ReplaceAllString(code, "$1-$2"); class != code {
		return []string{code, class}
	}
	return []string{code}
}

// closes returns what the instrument closed at on the days from the first to the last, as it was
// traded then, and the currency it is traded in. It is rate.ErrNoSource for one that is not there.
// adjusted asks for the closes with the splits and the dividends since taken out instead, as
// the source works them out.
func (y *Yahoo) closes(ctx context.Context, code string, from, to time.Time, adjusted bool) (currency string, closes []rate.Rate, err error) {
	for _, symbol := range symbolsOf(code) {
		currency, closes, err = y.closesOf(ctx, symbol, from, to, adjusted)
		if !errors.Is(err, rate.ErrNoSource) {
			return currency, closes, err
		}
	}
	return "", nil, err
}

func (y *Yahoo) closesOf(ctx context.Context, symbol string, from, to time.Time, adjusted bool) (string, []rate.Rate, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, y.baseURL+"/v8/finance/chart/"+url.PathEscape(symbol)+"?"+url.Values{
		"period1": {strconv.FormatInt(from.Unix(), 10)}, "period2": {strconv.Itoa(farAhead)}, "interval": {"1d"}, "events": {"split"},
	}.Encode(), nil)
	if err != nil {
		return "", nil, err
	}
	// It turns the name of the client of Go away.
	req.Header.Set("User-Agent", "maxos")
	resp, err := y.client.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("get the prices of %s: %w", symbol, err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", nil, fmt.Errorf("%s: %w", symbol, rate.ErrNoSource)
	default:
		return "", nil, fmt.Errorf("get the prices of %s: the answer is %s", symbol, resp.Status)
	}
	var in chart
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxChart)).Decode(&in); err != nil {
		return "", nil, fmt.Errorf("read the prices of %s: %w", symbol, err)
	}
	if len(in.Chart.Result) == 0 || len(in.Chart.Result[0].Timestamp) == 0 {
		return "", nil, fmt.Errorf("%s: %w", symbol, rate.ErrNoSource)
	}
	r := in.Chart.Result[0]
	if len(r.Indicators.Quote) == 0 || len(r.Indicators.Quote[0].Close) != len(r.Timestamp) {
		return "", nil, fmt.Errorf("read the prices of %s: there is not a close for each day", symbol)
	}
	series := r.Indicators.Quote[0].Close
	if adjusted {
		if len(r.Indicators.Adjusted) == 0 || len(r.Indicators.Adjusted[0].Close) != len(r.Timestamp) {
			return "", nil, fmt.Errorf("read the prices of %s: there is not an adjusted close for each day", symbol)
		}
		// These have the splits taken out, and are left so.
		series, r.Events.Splits = r.Indicators.Adjusted[0].Close, nil
	}
	// The day is that of the place of the exchange.
	dayOf := func(at int64) time.Time {
		return time.Unix(at+r.Meta.GMTOffset, 0).UTC().Truncate(24 * time.Hour)
	}
	splits := make([]split, 0, len(r.Events.Splits))
	for _, s := range r.Events.Splits {
		if !s.Numerator.IsPositive() || !s.Denominator.IsPositive() {
			return "", nil, fmt.Errorf("read the prices of %s: a split of %s for %s", symbol, s.Numerator, s.Denominator)
		}
		splits = append(splits, s)
	}
	var out []rate.Rate
	for i, at := range r.Timestamp {
		price := series[i]
		day := dayOf(at)
		if price == nil || !price.IsPositive() || day.Before(from) || day.After(to) {
			continue
		}
		value := *price
		for _, s := range splits {
			if day.Before(dayOf(s.Date)) {
				value = value.Mul(s.Numerator).Div(s.Denominator)
			}
		}
		next := rate.Rate{Value: value.Round(stockPlaces), On: day}
		if n := len(out); n > 0 && !out[n-1].On.Before(day) {
			// The price of now may come after the day it is of.
			if !out[n-1].On.Equal(day) {
				return "", nil, fmt.Errorf("the prices of %s are not in order", symbol)
			}
			out[n-1] = next
			continue
		}
		out = append(out, next)
	}
	currency, err := inWhole(r.Meta.Currency, out)
	if err != nil {
		return "", nil, fmt.Errorf("read the prices of %s: %w", symbol, err)
	}
	return currency, out, nil
}

// hundredths are the units that some exchanges have their prices in, with the currency that
// each is a hundredth of.
var hundredths = map[string]string{"GBp": "GBP", "GBX": "GBP", "ZAc": "ZAR", "ILA": "ILS"}

var isoCode = regexp.MustCompile(`^[A-Z]{3}$`)

// inWhole turns prices in the hundredths of a currency into the currency, in place, and returns
// which it is. A unit that it does not know is an error: a price in it could be off by a hundred.
func inWhole(unit string, prices []rate.Rate) (string, error) {
	if whole, ok := hundredths[unit]; ok {
		for i := range prices {
			prices[i].Value = prices[i].Value.Shift(-2)
		}
		return whole, nil
	}
	if !isoCode.MatchString(unit) {
		return "", fmt.Errorf("the prices are in %q", unit)
	}
	return unit, nil
}
