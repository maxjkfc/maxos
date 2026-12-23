package rate_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	adapter "github.com/maxjkfc/maxos/app/finance/adapter/out/rate"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
)

var sunday = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)

func source(t *testing.T, h http.HandlerFunc) *adapter.Frankfurter {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return adapter.NewFrankfurter(srv.URL)
}

func TestRateAsksTheCentralBankForTheDayAndSaysWhichDayItGot(t *testing.T) {
	var asked string
	src := source(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.String()
		// What the API answered for this Sunday.
		_, _ = io.WriteString(w, `[{"date":"2026-12-18","base":"USD","quote":"TWD","rate":33.105}]`)
	})

	got, err := src.Rate(context.Background(), "USD", sunday)

	if err != nil {
		t.Fatal(err)
	}
	if want := "/v2/rates?base=USD&date=2026-12-20&providers=CBC&quotes=TWD"; asked != want {
		t.Errorf("asked %s, want %s", asked, want)
	}
	if got.Value.String() != "33.105" || got.On.Format(time.DateOnly) != "2026-12-18" {
		t.Errorf("rate = %s of %s, want 33.105 of 2026-12-18", got.Value, got.On)
	}
}

func TestRateRefusesWhatIsNoRate(t *testing.T) {
	tests := []struct {
		name, body string
		status     int
		notFound   bool
	}{
		{name: "no rate", body: `[]`, status: 200, notFound: true},
		{name: "another currency", body: `[{"date":"2026-12-18","base":"JPY","quote":"TWD","rate":0.2}]`, status: 200, notFound: true},
		{name: "zero", body: `[{"date":"2026-12-18","base":"USD","quote":"TWD","rate":0}]`, status: 200},
		{name: "a page", body: `<html></html>`, status: 200},
		{name: "a failure", body: `[]`, status: 503},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			src := source(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			})
			_, err := src.Rate(context.Background(), "USD", sunday)
			if err == nil || errors.Is(err, rate.ErrNotFound) != tt.notFound {
				t.Errorf("err = %v, want an error that is ErrNotFound: %v", err, tt.notFound)
			}
		})
	}
}
