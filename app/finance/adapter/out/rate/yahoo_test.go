package rate_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
		"LATE":  quotes("USD", newYork, 23*3600, [][2]string{{"2025-06-02", "10"}}, ""),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/rates" {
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
		{"LATE", "2025-06-01", "2025-06-30", "06-02=300"},
	} {
		got, err := m.Prices(context.Background(), rate.Instrument{Code: tt.code, Kind: "stock"}, dayOf(tt.from), dayOf(tt.to))
		if err != nil || lines(got) != tt.want {
			t.Errorf("%s to %s: %s, %v, want %s", tt.code, tt.to, lines(got), err, tt.want)
		}
	}
	for code, none := range map[string]bool{"9999": true, "NOPE": true, "DOWN": false} {
		_, err := m.Prices(context.Background(), rate.Instrument{Code: code, Kind: "fund"}, dayOf("2025-06-01"), dayOf("2025-06-30"))
		if err == nil || errors.Is(err, rate.ErrNoSource) != none {
			t.Errorf("%s: %v, and that it is not there is %v", code, err, none)
		}
	}
}
