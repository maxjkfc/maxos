package rate_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	adapter "github.com/maxjkfc/maxos/app/finance/adapter/out/rate"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

// quotes is an answer of Yahoo: a close for each day, at the hour that the exchange opens.
func quotes(currency string, offset, opens int64, closes [][2]string, splits string) string {
	var at, price []string
	for _, c := range closes {
		at = append(at, fmt.Sprint(dayOf(c[0]).Unix()+opens-offset))
		price = append(price, c[1])
	}
	return fmt.Sprintf(`{"chart":{"result":[{"meta":{"currency":%q,"gmtoffset":%d},"timestamp":[%s],"events":{"splits":{%s}},"indicators":{"quote":[{"close":[%s]}]}}],"error":null}}`,
		currency, offset, strings.Join(at, ","), splits, strings.Join(price, ","))
}

func TestThePriceOfAStockIsWhatItWasTradedAtInTheBaseCurrency(t *testing.T) {
	const taipei, newYork = 8 * 3600, -5 * 3600
	splitOn := func(day string, offset, opens int64, numerator, denominator string) string {
		at := dayOf(day).Unix() + opens - offset
		return fmt.Sprintf(`"%d":{"date":%d,"numerator":%s,"denominator":%s}`, at, at, numerator, denominator)
	}
	answers := map[string]string{
		// The closes from before a split come divided by it. The day without a trade has null, and
		// that of today comes twice, the second time with the price of now.
		"0050.TW": quotes("TWD", taipei, 9*3600, [][2]string{{"2025-06-02", "43.974998474121094"}, {"2025-06-03", "null"}, {"2025-06-18", "47.1"}, {"2025-06-19", "47"}, {"2025-06-19", "47.25"}},
			splitOn("2025-06-18", taipei, 9*3600, "4", "1")),
		// Two of them, of which one is a stock dividend.
		"2887.TW": quotes("TWD", taipei, 9*3600, [][2]string{{"2025-07-01", "7.797"}, {"2025-08-01", "8"}, {"2025-09-01", "9"}},
			splitOn("2025-08-01", taipei, 9*3600, "1010", "1000")+","+splitOn("2025-09-01", taipei, 9*3600, "2", "1")),
		"6488.TWO": quotes("TWD", taipei, 9*3600, [][2]string{{"2025-06-02", "500"}}, ""),
		// It opens at half past nine there, on the day that it is there.
		"AAPL":  quotes("USD", newYork, 9*3600+1800, [][2]string{{"2025-06-02", "200"}, {"2025-06-03", "201.5"}}, ""),
		"BRK-B": quotes("USD", newYork, 9*3600+1800, [][2]string{{"2025-06-02", "500"}}, ""),
		// In pence, and at a point that is an exchange.
		"VOD.L": quotes("GBp", 0, 8*3600, [][2]string{{"2025-06-02", "75.5"}}, ""),
		"ODD":   quotes("USd", newYork, 9*3600, [][2]string{{"2025-06-02", "75"}}, ""),
		"SHORT": strings.Replace(quotes("USD", newYork, 9*3600, [][2]string{{"2025-06-02", "75"}, {"2025-06-03", "76"}}, ""), "[75,76]", "[75]", 1),
		"ZERO":  quotes("USD", newYork, 9*3600, [][2]string{{"2025-06-02", "75"}}, splitOn("2025-06-03", newYork, 9*3600, "2", "0")),
		// Both markets have one of this code.
		"1101.TW":  quotes("TWD", taipei, 9*3600, [][2]string{{"2025-06-02", "30"}}, ""),
		"1101.TWO": quotes("TWD", taipei, 9*3600, [][2]string{{"2025-06-02", "99"}}, ""),
		"LATE":     quotes("USD", newYork, 23*3600, [][2]string{{"2025-06-02", "10"}}, ""),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/rates" {
			if r.URL.Query().Get("base") == "GBP" {
				_, _ = fmt.Fprint(w, `[{"date":"2025-05-30","base":"GBP","quote":"TWD","rate":40}]`)
				return
			}
			_, _ = fmt.Fprint(w, `[{"date":"2025-05-30","base":"USD","quote":"TWD","rate":30},{"date":"2025-06-03","base":"USD","quote":"TWD","rate":32}]`)
			return
		}
		if r.Header.Get("User-Agent") == "" || strings.HasPrefix(r.Header.Get("User-Agent"), "Go-http-client") {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		symbol := strings.TrimPrefix(r.URL.Path, "/v8/finance/chart/")
		if symbol == "DOWN" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		// Splits come only when they are asked for, up to the last day that is.
		q := r.URL.Query()
		if q.Get("interval") != "1d" || q.Get("period1") == "0" {
			t.Errorf("asked %s", r.URL.RawQuery)
		}
		if until, _ := strconv.ParseInt(q.Get("period2"), 10, 64); q.Get("events") != "split" || until < dayOf("2027-01-01").Unix() {
			t.Errorf("asked %s, which leaves later splits out", r.URL.RawQuery)
		}
		answer, ok := answers[symbol]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			answer = `{"chart":{"result":null,"error":{"code":"Not Found"}}}`
		}
		_, _ = fmt.Fprint(w, answer)
	}))
	defer srv.Close()
	m := adapter.NewMarket(adapter.NewFrankfurter(srv.URL), srv.URL, adapter.NewYahoo(srv.URL))
	for _, tt := range []struct{ code, from, to, want string }{
		{"0050", "2025-06-01", "2025-06-30", "06-02=175.9 06-18=47.1 06-19=47.25"},
		// The split is after the last day that is asked for, and is taken out all the same.
		{"0050", "2025-06-01", "2025-06-10", "06-02=175.9"},
		{"2887", "2025-07-01", "2025-09-30", "07-01=15.7499 08-01=16 09-01=9"},
		{"6488", "2025-06-01", "2025-06-30", "06-02=500"},
		{"AAPL", "2025-06-01", "2025-06-30", "06-02=6000 06-03=6448"},
		{"BRK.B", "2025-06-01", "2025-06-30", "06-02=15000"},
		{"VOD.L", "2025-06-01", "2025-06-30", "06-02=30.2"},
		{"1101", "2025-06-01", "2025-06-30", "06-02=30"},
		{"LATE", "2025-06-01", "2025-06-30", "06-02=300"},
	} {
		got, err := m.Prices(context.Background(), rate.Instrument{Code: tt.code, Kind: "stock"}, dayOf(tt.from), dayOf(tt.to))
		if err != nil || lines(got) != tt.want {
			t.Errorf("%s to %s: %s, %v, want %s", tt.code, tt.to, lines(got), err, tt.want)
		}
	}
	// Asked for adjusted, the closes are those that the source took the splits and the dividends
	// out of, as they come; one that it has none of is an error, and not a price as it was traded.
	answers["0056.TW"] = strings.Replace(quotes("TWD", taipei, 9*3600, [][2]string{{"2025-06-02", "40"}, {"2025-06-18", "10.5"}}, splitOn("2025-06-18", taipei, 9*3600, "4", "1")),
		`"indicators":{`, `"indicators":{"adjclose":[{"adjclose":[9.1,10.2]}],`, 1)
	// A day without an adjusted close is left out, as one without a close is.
	answers["0057.TW"] = strings.Replace(quotes("TWD", taipei, 9*3600, [][2]string{{"2025-06-02", "40"}, {"2025-06-03", "41"}}, ""),
		`"indicators":{`, `"indicators":{"adjclose":[{"adjclose":[null,39.5]}],`, 1)
	if got, err := m.Prices(context.Background(), rate.Instrument{Code: "0057", Kind: "stock", Adjusted: true}, dayOf("2025-06-01"), dayOf("2025-06-30")); err != nil || lines(got) != "06-03=39.5" {
		t.Errorf("0057, adjusted: %s, %v", lines(got), err)
	}
	for adjusted, want := range map[bool]string{true: "06-02=9.1 06-18=10.2", false: "06-02=160 06-18=10.5"} {
		got, err := m.Prices(context.Background(), rate.Instrument{Code: "0056", Kind: "stock", Adjusted: adjusted}, dayOf("2025-06-01"), dayOf("2025-06-30"))
		if err != nil || lines(got) != want {
			t.Errorf("0056, adjusted %v: %s, %v, want %s", adjusted, lines(got), err, want)
		}
	}
	if got, err := m.Prices(context.Background(), rate.Instrument{Code: "6488", Kind: "stock", Adjusted: true}, dayOf("2025-06-01"), dayOf("2025-06-30")); err == nil || errors.Is(err, rate.ErrNoSource) {
		t.Errorf("adjusted closes that the source does not give: %s, %v", lines(got), err)
	}
	for code, none := range map[string]bool{"9999": true, "NOPE": true, "DOWN": false, "ODD": false, "SHORT": false, "ZERO": false} {
		_, err := m.Prices(context.Background(), rate.Instrument{Code: code, Kind: "fund"}, dayOf("2025-06-01"), dayOf("2025-06-30"))
		if err == nil || errors.Is(err, rate.ErrNoSource) != none {
			t.Errorf("%s: %v, and that it is not there is %v", code, err, none)
		}
	}
}

// TestTheRatesOfACurrencyAreAskedForOnce: whatever is priced in it.
func TestTheRatesOfACurrencyAreAskedForOnce(t *testing.T) {
	var rates atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/rates" {
			rates.Add(1)
			_, _ = fmt.Fprint(w, `[{"date":"2025-06-02","base":"USD","quote":"TWD","rate":30}]`)
			return
		}
		_, _ = fmt.Fprint(w, quotes("USD", 0, 9*3600, [][2]string{{"2025-06-02", "2"}}, ""))
	}))
	defer srv.Close()
	now := dayOf("2025-06-30")
	bank := adapter.NewShared(adapter.NewFrankfurter(srv.URL), func() time.Time { return now }, slog.New(slog.DiscardHandler))
	m := adapter.NewMarket(bank, srv.URL, adapter.NewYahoo(srv.URL))
	var asking sync.WaitGroup
	for _, code := range []string{"AAPL", "MSFT", "NVDA", "TSLA"} {
		asking.Go(func() {
			got, err := m.Prices(context.Background(), rate.Instrument{Code: code, Kind: "stock"}, dayOf("2025-06-01"), dayOf("2025-06-30"))
			if err != nil || lines(got) != "06-02=60" {
				t.Errorf("%s: %s, %v", code, lines(got), err)
			}
		})
	}
	asking.Wait()
	if n := rates.Load(); n != 1 {
		t.Errorf("the rates were asked for %d times", n)
	}
	// They are for one page: a while later they are asked for again.
	now = now.Add(2 * time.Minute)
	if _, err := m.Prices(context.Background(), rate.Instrument{Code: "AAPL", Kind: "stock"}, dayOf("2025-06-01"), dayOf("2025-06-30")); err != nil || rates.Load() != 2 {
		t.Errorf("two minutes later they were asked for %d times, %v", rates.Load(), err)
	}
}

// TestAFailureOfTheRatesIsNotRememberedAsPricesThatLackDays: once the rates are there again, so
// are the prices, a minute later and not an hour.
func TestAFailureOfTheRatesIsNotRememberedAsPricesThatLackDays(t *testing.T) {
	down := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/v2/rates":
			_, _ = fmt.Fprint(w, quotes("USD", 0, 9*3600, [][2]string{{"2024-06-03", "1"}, {"2025-06-02", "2"}}, ""))
		case down:
			w.WriteHeader(http.StatusServiceUnavailable)
		case r.URL.Query().Get("from") < "2024-06-03":
			_, _ = fmt.Fprint(w, `[{"date":"2024-06-03","base":"USD","quote":"TWD","rate":32},{"date":"2025-06-02","base":"USD","quote":"TWD","rate":30}]`)
		default:
			_, _ = fmt.Fprint(w, `[{"date":"2025-06-02","base":"USD","quote":"TWD","rate":30}]`)
		}
	}))
	defer srv.Close()
	now, quiet := dayOf("2025-06-30"), slog.New(slog.DiscardHandler)
	clock := func() time.Time { return now }
	h := adapter.NewCached(adapter.NewMarket(adapter.NewShared(adapter.NewFrankfurter(srv.URL), clock, quiet), srv.URL, adapter.NewYahoo(srv.URL)), clock, quiet)
	apple, dollar := rate.Instrument{Code: "AAPL", Kind: "stock"}, rate.Instrument{Code: "USD", Kind: "fiat", IsCurrency: true}
	ctx := context.Background()
	if _, err := h.Prices(ctx, dollar, dayOf("2025-05-20"), dayOf("2025-06-30")); err != nil {
		t.Fatal(err)
	}
	down = true
	if got, err := h.Prices(ctx, apple, dayOf("2024-06-01"), dayOf("2025-06-30")); err == nil {
		t.Errorf("without all the rates: %s", lines(got))
	}
	down, now = false, now.Add(2*time.Minute)
	if got, err := h.Prices(ctx, apple, dayOf("2024-06-01"), dayOf("2025-06-30")); err != nil || lines(got) != "06-03=32 06-02=60" {
		t.Errorf("two minutes later: %s, %v", lines(got), err)
	}
}
