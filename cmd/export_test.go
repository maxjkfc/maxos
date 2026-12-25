package cmd

import (
	"log/slog"
	"time"

	"go.uber.org/fx"

	financeusecase "github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// FetchInvoicesByTheClock is fetchInvoicesByTheClock with the times a test gives, which
// need not be minutes and hours.
func FetchInvoicesByTheClock(lc fx.Lifecycle, fetch financeusecase.FetchInvoices, first, every, again time.Duration, logger *slog.Logger) {
	fetchInvoicesByTheClock(lc, fetch, invoiceTimes{first: first, every: every, again: again}, logger)
}
