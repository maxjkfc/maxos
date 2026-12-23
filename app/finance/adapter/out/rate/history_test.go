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
	"testing"
	"time"

	"github.com/shopspring/decimal"

	adapter "github.com/maxjkfc/maxos/app/finance/adapter/out/rate"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

func dayOf(s string) time.Time {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return d
}

func lines(prices []rate.Rate) string {
	out := make([]string, len(prices))
	for i, p := range prices {
		out[i] = p.On.Format("01-02") + "=" + p.Value.String()
	}
	return strings.Join(out, " ")
}

func TestPricesOfCryptoAreItsClosesAtTheRateOfTheDollarOfTheDayOrBefore(t *testing.T) {
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, r.URL.Path+"?"+r.URL.Query().Get("symbol")+r.URL.Query().Get("base"))
		if r.URL.Path == "/v2/rates" {
			_, _ = fmt.Fprint(w, `[{"date":"2026-10-02","base":"USD","quote":"TWD","rate":30},{"date":"2026-10-05","base":"USD","quote":"TWD","rate":32}]`)
			return
		}
		for i, close := range []string{"100", "110", "120"} {
			at := dayOf("2026-10-03").AddDate(0, 0, i)
			_, _ = fmt.Fprint(w, map[bool]string{true: "[", false: ","}[i == 0], `[`, at.UnixMilli(), `,"1","1","1","`, close, `","9"]`)
		}
		_, _ = fmt.Fprint(w, "]")
	}))
	defer srv.Close()
	m := adapter.NewMarket(adapter.NewFrankfurter(srv.URL), srv.URL)
	ctx := context.Background()

	got, err := m.Prices(ctx, rate.Instrument{Code: "BTC", Kind: "crypto"}, dayOf("2026-10-03"), dayOf("2026-10-05"))
	if err != nil || lines(got) != "10-03=3000 10-04=3300 10-05=3840" {
		t.Errorf("BTC: %s, %v", lines(got), err)
	}
	got, err = m.Prices(ctx, rate.Instrument{Code: "USDT", Kind: "crypto", IsCurrency: true}, dayOf("2026-10-02"), dayOf("2026-10-05"))
	if err != nil || lines(got) != "10-02=30 10-05=32" {
		t.Errorf("USDT: %s, %v", lines(got), err)
	}
	if want := "/v2/rates?USD /api/v3/klines?BTCUSDT /v2/rates?USD"; strings.Join(asked, " ") != want {
		t.Errorf("asked %q, want %q", asked, want)
	}
	if _, err := m.Prices(ctx, rate.Instrument{Code: "2330", Kind: "stock"}, dayOf("2026-10-02"), dayOf("2026-10-05")); !errors.Is(err, rate.ErrNoSource) {
		t.Errorf("a stock: %v, want ErrNoSource", err)
	}
}

func TestMoreDaysThanACallHoldsAreAskedForInTurn(t *testing.T) {
	from := dayOf("2024-01-01")
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/rates" {
			var weeks []string
			for d := from.AddDate(0, 0, -3); d.Before(from.AddDate(0, 0, 1500)); d = d.AddDate(0, 0, 7) {
				weeks = append(weeks, `{"date":"`+d.Format(time.DateOnly)+`","base":"USD","quote":"TWD","rate":1}`)
			}
			_, _ = fmt.Fprint(w, "["+strings.Join(weeks, ",")+"]")
			return
		}
		calls++
		start, _ := strconv.ParseInt(r.URL.Query().Get("startTime"), 10, 64)
		end, _ := strconv.ParseInt(r.URL.Query().Get("endTime"), 10, 64)
		var rows []string
		for at := start; at <= end && len(rows) < 1000; at += 24 * 3600 * 1000 {
			rows = append(rows, fmt.Sprintf(`[%d,"1","1","1","5"]`, at))
		}
		_, _ = fmt.Fprint(w, "["+strings.Join(rows, ",")+"]")
	}))
	defer srv.Close()
	got, err := adapter.NewMarket(adapter.NewFrankfurter(srv.URL), srv.URL).Prices(context.Background(),
		rate.Instrument{Code: "BTC", Kind: "crypto"}, from, from.AddDate(0, 0, 1499))
	if err != nil || len(got) != 1500 || calls != 2 || !got[1499].On.Equal(from.AddDate(0, 0, 1499)) {
		t.Errorf("%d prices in %d calls, %v, want 1500 in 2", len(got), calls, err)
	}
}

func TestWhatIsNoPriceIsRefused(t *testing.T) {
	for name, body := range map[string]string{
		"nothing": `[[1790985600000,"1","1","1","0"]]`, "words": `[[1790985600000,"1","1","1","x"]]`,
		"too few fields": `[[1790985600000]]`, "an error": `{"code":-1121}`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v2/rates" {
					_, _ = fmt.Fprint(w, `[{"date":"2026-10-02","base":"USD","quote":"TWD","rate":30}]`)
					return
				}
				_, _ = fmt.Fprint(w, body)
			}))
			defer srv.Close()
			if got, err := adapter.NewMarket(adapter.NewFrankfurter(srv.URL), srv.URL).Prices(context.Background(),
				rate.Instrument{Code: "BTC", Kind: "crypto"}, dayOf("2026-10-03"), dayOf("2026-10-03")); err == nil {
				t.Errorf("prices %s, want an error", lines(got))
			}
		})
	}
}

// counting answers a price for each day, or fails.
type counting struct {
	asked []string
	err   error
}

func (c *counting) Prices(_ context.Context, _ rate.Instrument, from, to time.Time) ([]rate.Rate, error) {
	c.asked = append(c.asked, from.Format("01-02")+".."+to.Format("01-02"))
	if c.err != nil {
		return nil, c.err
	}
	var out []rate.Rate
	for d := from; !d.After(to); d = d.AddDate(0, 0, 1) {
		out = append(out, rate.Rate{Value: decimal.NewFromInt(int64(len(c.asked))), On: d})
	}
	return out, nil
}

func TestPricesAreKeptForAWhileAndOutliveAFailure(t *testing.T) {
	now := time.Date(2026, 10, 10, 9, 0, 0, 0, time.UTC)
	src := &counting{}
	var logged strings.Builder
	c := adapter.NewCached(src, func() time.Time { return now }, slog.New(slog.NewTextHandler(&logged, nil)))
	ask := func(from, to string) string {
		t.Helper()
		got, err := c.Prices(context.Background(), rate.Instrument{Code: "USD"}, dayOf(from), dayOf(to))
		if err != nil {
			return err.Error()
		}
		return lines(got)
	}
	want := func(got, want string, calls int) {
		t.Helper()
		if got != want || len(src.asked) != calls {
			t.Errorf("%s after asking %v, want %s after %d", got, src.asked, want, calls)
		}
	}
	src.err = errors.New("down")
	want(ask("2026-10-05", "2026-10-05"), "down", 1)
	want(ask("2026-10-05", "2026-10-05"), "down", 1) // left alone for a minute
	now, src.err = now.Add(2*time.Minute), nil
	want(ask("2026-10-05", "2026-10-06"), "10-05=2 10-06=2", 2)
	want(ask("2026-10-06", "2026-10-06"), "10-06=2", 2)
	want(ask("2026-10-04", "2026-10-04"), "10-04=3", 3) // an earlier day: all of it is asked for
	if src.asked[2] != "10-04..10-06" {
		t.Errorf("asked %v, want what was known too", src.asked)
	}
	now, src.err = now.Add(2*time.Hour), errors.New("down")
	want(ask("2026-10-05", "2026-10-06"), "10-05=3 10-06=3", 4)
	want(ask("2026-10-05", "2026-10-06"), "10-05=3 10-06=3", 4)
	if n := strings.Count(logged.String(), "instrument=USD err=down"); n != 2 {
		t.Errorf("the failures are logged %d times, want 2:\n%s", n, logged.String())
	}
}

func TestACloseIsNotTurnedIntoTheBaseCurrencyAtARateThatIsTooOld(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/rates" {
			_, _ = fmt.Fprint(w, `[{"date":"2026-10-01","base":"USD","quote":"TWD","rate":30}]`)
			return
		}
		_, _ = fmt.Fprintf(w, `[[%d,"1","1","1","2"],[%d,"1","1","1","3"]]`, dayOf("2026-10-15").UnixMilli(), dayOf("2026-10-16").UnixMilli())
	}))
	defer srv.Close()
	got, err := adapter.NewMarket(adapter.NewFrankfurter(srv.URL), srv.URL).Prices(context.Background(),
		rate.Instrument{Code: "BTC", Kind: "crypto"}, dayOf("2026-10-15"), dayOf("2026-10-16"))
	if err != nil || lines(got) != "10-15=60" {
		t.Errorf("prices %s, %v, want only the day that has a rate of two weeks before", lines(got), err)
	}
}
