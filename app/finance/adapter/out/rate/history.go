package rate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

// BinanceURL is the public market data of Binance, which needs no key. All it is told is the
// code of an instrument and days.
const BinanceURL = "https://data-api.binance.vision"

const (
	klinesPerCall = 1000
	// rateGap is how long before the first day the rates of the dollar are asked for, so that
	// a first day that has none has the last one before it.
	rateGap = 14 * 24 * time.Hour
)

// Market implements rate.History: a currency has the rates of the central bank of Taiwan,
// USDT those of the dollar, and another crypto the daily close on Binance in USDT, at the rate
// of the dollar. A stock or a fund has its close on Yahoo, at the rate of its currency.
type Market struct {
	bank       rate.History // of the currencies
	stocks     *Yahoo
	binanceURL string
	client     *http.Client
}

var _ rate.History = (*Market)(nil)

// NewMarket returns a history that asks the bank for currencies, which is asked again for each
// instrument that is priced in one, so that it should remember what it answered, the API at binanceURL for
// crypto, and the other for stocks and funds.
func NewMarket(bank rate.History, binanceURL string, stocks *Yahoo) *Market {
	return &Market{bank: bank, stocks: stocks, binanceURL: binanceURL, client: &http.Client{Timeout: fetchTimeout}}
}

// Prices asks for all the days at once.
func (m *Market) Prices(ctx context.Context, i rate.Instrument, from, to time.Time) ([]rate.Rate, error) {
	switch {
	case i.Kind == "crypto" && i.Code == "USDT":
		return m.bank.Prices(ctx, currencyOf("USD"), from, to)
	case i.Kind == "crypto":
		dollars, err := m.bank.Prices(ctx, currencyOf("USD"), from.Add(-rateGap), to)
		if err != nil {
			return nil, err
		}
		closes, err := m.closes(ctx, i.Code, from, to)
		if err != nil {
			return nil, err
		}
		return inBase(closes, dollars), nil
	case i.Kind == "stock" || i.Kind == "fund":
		currency, closes, err := m.stocks.closes(ctx, i.Code, from, to, i.Adjusted)
		if err != nil || currency == "TWD" {
			return closes, err
		}
		rates, err := m.bank.Prices(ctx, currencyOf(currency), from.Add(-rateGap), to)
		if err != nil {
			return nil, err
		}
		return inBase(closes, rates), nil
	case i.Kind == "fiat":
		return m.bank.Prices(ctx, currencyOf(i.Code), from, to)
	default:
		return nil, fmt.Errorf("%s: %w", i.Code, rate.ErrNoSource)
	}
}

// inBase turns closes in another currency into the base currency, each with the last rate of
// it of its day or before. A close with none in the two weeks before it is left out.
func inBase(closes, rates []rate.Rate) []rate.Rate {
	out := make([]rate.Rate, 0, len(closes))
	next := 0
	for _, c := range closes {
		for next < len(rates) && !rates[next].On.After(c.On) {
			next++
		}
		if next > 0 && c.On.Sub(rates[next-1].On) <= rateGap {
			out = append(out, rate.Rate{Value: c.Value.Mul(rates[next-1].Value), On: c.On})
		}
	}
	return out
}

func currencyOf(code string) rate.Instrument {
	return rate.Instrument{Code: code, Kind: "fiat", IsCurrency: true}
}

// Prices are the rates of a currency.
func (f *Frankfurter) Prices(ctx context.Context, i rate.Instrument, from, to time.Time) ([]rate.Rate, error) {
	return f.rates(ctx, i.Code, from, to)
}

// rates asks for the rates of the days. The API leaves out the days that have none.
func (f *Frankfurter) rates(ctx context.Context, currency string, from, to time.Time) ([]rate.Rate, error) {
	var rows []bankRate
	err := getJSON(ctx, f.client, f.baseURL+"/v2/rates?"+url.Values{
		"from": {from.Format(time.DateOnly)}, "to": {to.Format(time.DateOnly)},
		"base": {currency}, "quotes": {"TWD"}, "providers": {"CBC"},
	}.Encode(), &rows)
	if err != nil {
		return nil, fmt.Errorf("get the rates of %s: %w", currency, err)
	}
	out := make([]rate.Rate, 0, len(rows))
	for _, r := range rows {
		if r.Base != currency || r.Quote != "TWD" {
			continue
		}
		parsed, err := r.parse()
		if err != nil {
			return nil, fmt.Errorf("read the rates of %s: %w", currency, err)
		}
		if n := len(out); n > 0 && !parsed.On.After(out[n-1].On) {
			return nil, fmt.Errorf("the rates of %s are not in order", currency)
		}
		out = append(out, parsed)
	}
	return out, nil
}

// closes asks for the daily closes of the instrument in USDT, a thousand days at a time. A
// day is a day of UTC, and that of today is not over: its close is the price of now.
func (m *Market) closes(ctx context.Context, code string, from, to time.Time) ([]rate.Rate, error) {
	var out []rate.Rate
	for start := from; !start.After(to); {
		var rows [][]json.RawMessage
		err := getJSON(ctx, m.client, m.binanceURL+"/api/v3/klines?"+url.Values{
			"symbol": {code + "USDT"}, "interval": {"1d"}, "limit": {strconv.Itoa(klinesPerCall)},
			"startTime": {strconv.FormatInt(start.UnixMilli(), 10)}, "endTime": {strconv.FormatInt(to.UnixMilli(), 10)},
		}.Encode(), &rows)
		if err != nil {
			return nil, fmt.Errorf("get the prices of %s: %w", code, err)
		}
		for _, row := range rows {
			price, err := parseKline(row)
			if err != nil {
				return nil, fmt.Errorf("read the prices of %s: %w", code, err)
			}
			if price.On.Before(start) {
				return nil, fmt.Errorf("the prices of %s are not in order", code)
			}
			out = append(out, price)
			start = price.On.AddDate(0, 0, 1)
		}
		if len(rows) < klinesPerCall {
			break
		}
	}
	return out, nil
}

// parseKline reads a day: its first field is when it opened, in milliseconds, and its fifth
// the close, as text.
func parseKline(row []json.RawMessage) (rate.Rate, error) {
	if len(row) < 5 {
		return rate.Rate{}, fmt.Errorf("a day has %d fields", len(row))
	}
	var opened int64
	var closed decimal.Decimal
	if err := json.Unmarshal(row[0], &opened); err != nil {
		return rate.Rate{}, err
	}
	if err := json.Unmarshal(row[4], &closed); err != nil {
		return rate.Rate{}, err
	}
	if !closed.IsPositive() {
		return rate.Rate{}, fmt.Errorf("a close is %s", closed)
	}
	return rate.Rate{Value: closed, On: time.UnixMilli(opened).UTC().Truncate(24 * time.Hour)}, nil
}

func getJSON(ctx context.Context, client *http.Client, address string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the answer is %s", resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(into)
}
