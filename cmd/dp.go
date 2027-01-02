package cmd

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/fx"

	catalogpg "github.com/maxjkfc/maxos/app/catalog/adapter/out/persistence/postgres"
	catalogarea "github.com/maxjkfc/maxos/app/catalog/usecase/area"
	catalogparty "github.com/maxjkfc/maxos/app/catalog/usecase/party"
	catalogrepo "github.com/maxjkfc/maxos/app/catalog/usecase/port/out/repo"
	catalogproject "github.com/maxjkfc/maxos/app/catalog/usecase/project"
	catalogreferences "github.com/maxjkfc/maxos/app/catalog/usecase/references"
	catalogtag "github.com/maxjkfc/maxos/app/catalog/usecase/tag"
	financemcp "github.com/maxjkfc/maxos/app/finance/adapter/in/mcp"
	financeclaude "github.com/maxjkfc/maxos/app/finance/adapter/out/claude"
	financeinvos "github.com/maxjkfc/maxos/app/finance/adapter/out/invos"
	financepg "github.com/maxjkfc/maxos/app/finance/adapter/out/persistence/postgres"
	financerateout "github.com/maxjkfc/maxos/app/finance/adapter/out/rate"
	financeaccount "github.com/maxjkfc/maxos/app/finance/usecase/account"
	financeanalysis "github.com/maxjkfc/maxos/app/finance/usecase/analysis"
	financebookkeeping "github.com/maxjkfc/maxos/app/finance/usecase/bookkeeping"
	financebudget "github.com/maxjkfc/maxos/app/finance/usecase/budget"
	financecategory "github.com/maxjkfc/maxos/app/finance/usecase/category"
	financeinstitution "github.com/maxjkfc/maxos/app/finance/usecase/institution"
	financeinstrument "github.com/maxjkfc/maxos/app/finance/usecase/instrument"
	financeinvoice "github.com/maxjkfc/maxos/app/finance/usecase/invoice"
	financeledger "github.com/maxjkfc/maxos/app/finance/usecase/ledger"
	financemodelcost "github.com/maxjkfc/maxos/app/finance/usecase/modelcost"
	financenetworth "github.com/maxjkfc/maxos/app/finance/usecase/networth"
	financeperiod "github.com/maxjkfc/maxos/app/finance/usecase/period"
	financeusecase "github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	financeadvisor "github.com/maxjkfc/maxos/app/finance/usecase/port/out/advisor"
	financeclock "github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	financeinvoices "github.com/maxjkfc/maxos/app/finance/usecase/port/out/invoices"
	financerate "github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	financerepo "github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	financetx "github.com/maxjkfc/maxos/app/finance/usecase/port/out/tx"
	financerecurring "github.com/maxjkfc/maxos/app/finance/usecase/recurring"
	financeretirement "github.com/maxjkfc/maxos/app/finance/usecase/retirement"
	financereview "github.com/maxjkfc/maxos/app/finance/usecase/review"
	financescan "github.com/maxjkfc/maxos/app/finance/usecase/scan"
	importerfile "github.com/maxjkfc/maxos/app/importer/adapter/out/file"
	"github.com/maxjkfc/maxos/app/importer/usecase/moze"
	importermapping "github.com/maxjkfc/maxos/app/importer/usecase/port/out/mapping"
	importerrates "github.com/maxjkfc/maxos/app/importer/usecase/port/out/rates"
	importersource "github.com/maxjkfc/maxos/app/importer/usecase/port/out/source"
	inboxmcp "github.com/maxjkfc/maxos/app/inbox/adapter/in/mcp"
	inboxpg "github.com/maxjkfc/maxos/app/inbox/adapter/out/persistence/postgres"
	"github.com/maxjkfc/maxos/app/inbox/usecase/capture"
	"github.com/maxjkfc/maxos/app/inbox/usecase/listrecent"
	inboxrepo "github.com/maxjkfc/maxos/app/inbox/usecase/port/out/repo"
	"github.com/maxjkfc/maxos/pkg/cfaccess"
	"github.com/maxjkfc/maxos/pkg/clock"
	"github.com/maxjkfc/maxos/pkg/config"
	"github.com/maxjkfc/maxos/pkg/log"
	"github.com/maxjkfc/maxos/pkg/mcpserver"
	"github.com/maxjkfc/maxos/pkg/postgres"
)

// registrarGroup is the Fx value group that collects the MCP tool registrar of
// every context. Adding a context's tools to the server means providing its
// registrar into this group.
const registrarGroup = `group:"mcp.registrars"`

// InfraModule provides what every command needs: the logger, the Postgres pool
// and the clock, which tells the time in the timezone of the config. The command
// supplies config.Config itself (fx.Supply), so that a configuration mistake
// reaches the user as a plain error.
func InfraModule() fx.Option {
	return fx.Options(
		// Failures come back to the command as errors; Fx's own event log would
		// only repeat them.
		fx.NopLogger,
		fx.Provide(log.New, newPool, newClock),
		// The timezone as a *time.Location, for what reads the time of day of a record.
		fx.Provide(newLocation),
	)
}

// newClock is the clock the finance use cases tell today by: the wall clock in
// the timezone the application is configured with (MAXOS_TIMEZONE).
func newClock(cfg config.Config) financeclock.Clock {
	return clock.New(cfg.Timezone)
}

// newLocation is where the user lives (MAXOS_TIMEZONE): the use cases that read the
// time of day of a record, as the importer does, read it there.
func newLocation(cfg config.Config) *time.Location {
	return cfg.Timezone
}

// newPool builds the pool and ties it to the app: the database is checked when
// the app starts and the pool is closed when it stops.
func newPool(lc fx.Lifecycle, cfg config.Config) (*pgxpool.Pool, error) {
	open := postgres.NewPool
	if cfg.ReadOnly {
		open = postgres.NewReadOnlyPool
	}
	pool, err := open(context.Background(), cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}
	lc.Append(fx.Hook{
		OnStart: func(ctx context.Context) error {
			if err := pool.Ping(ctx); err != nil {
				return fmt.Errorf("ping database: %w", err)
			}
			return nil
		},
		OnStop: func(context.Context) error {
			pool.Close()
			return nil
		},
	})
	return pool, nil
}

// InboxModule wires the inbox context: its Postgres repo, its use cases and its
// MCP tools.
func InboxModule() fx.Option {
	return fx.Module("inbox",
		fx.Provide(
			fx.Annotate(inboxpg.NewInboxRepo, fx.As(new(inboxrepo.InboxRepo))),
			fx.Annotate(inboxmcp.NewRegistrar, fx.ResultTags(registrarGroup)),
		),
		capture.Module(),
		listrecent.Module(),
	)
}

// CatalogModule wires the catalog context: its Postgres repos and its use cases.
// The finance ledger calls VerifyReferences, ResolveProjectDefaults,
// ResolveProjectArea and ListParties, and the finance budgets VerifyReferences,
// ListAreas and ListProjects; the MCP tools will use the rest.
func CatalogModule() fx.Option {
	return fx.Module("catalog",
		fx.Provide(
			fx.Annotate(catalogpg.NewAreaRepo, fx.As(new(catalogrepo.AreaRepo))),
			fx.Annotate(catalogpg.NewProjectRepo, fx.As(new(catalogrepo.ProjectRepo))),
			fx.Annotate(catalogpg.NewPartyRepo, fx.As(new(catalogrepo.PartyRepo))),
			fx.Annotate(catalogpg.NewTagRepo, fx.As(new(catalogrepo.TagRepo))),
		),
		catalogarea.Module(),
		catalogproject.Module(),
		catalogparty.Module(),
		catalogtag.Module(),
		catalogreferences.Module(),
	)
}

// FinanceModule wires the finance context: its Postgres repos and its use cases.
// That is the reference data (instruments, institutions, accounts, categories), the
// ledger and the budgets. The ledger and the budgets open their database
// transactions through the same pool as the repos, and call the catalog, so the
// app must include CatalogModule too. They tell today by a financeclock.Clock,
// which InfraModule provides and a test supplies.
func FinanceModule() fx.Option {
	return fx.Module("finance",
		fx.Provide(
			fx.Annotate(financepg.NewInstrumentRepo, fx.As(new(financerepo.InstrumentRepo))),
			fx.Annotate(financepg.NewInstitutionRepo, fx.As(new(financerepo.InstitutionRepo))),
			fx.Annotate(financepg.NewAccountRepo, fx.As(new(financerepo.AccountRepo))),
			fx.Annotate(financepg.NewCategoryRepo, fx.As(new(financerepo.CategoryRepo))),
			fx.Annotate(financepg.NewTransactionRepo, fx.As(new(financerepo.TransactionRepo))),
			fx.Annotate(financepg.NewBudgetRepo, fx.As(new(financerepo.BudgetRepo))),
			fx.Annotate(financepg.NewRecurringRepo, fx.As(new(financerepo.RecurringRepo))),
			fx.Annotate(financepg.NewCostBasisRepo, fx.As(new(financerepo.CostBasisRepo))),
			fx.Annotate(financepg.NewGoalRepo, fx.As(new(financerepo.GoalRepo))),
			fx.Annotate(financepg.NewMixRepo, fx.As(new(financerepo.MixRepo))),
			fx.Annotate(financepg.NewRuleRepo, fx.As(new(financerepo.RuleRepo))),
			fx.Annotate(financepg.NewImportRetirementRepo, fx.As(new(financerepo.ImportRetirementRepo))),
			fx.Annotate(financepg.NewPriceRepo, fx.As(new(financerateout.Store))),
			fx.Annotate(postgres.NewDB, fx.As(new(financetx.Transactor))),
		),
		financeinstrument.Module(),
		financeinstitution.Module(),
		financeaccount.Module(),
		financecategory.Module(),
		financeledger.Module(),
		financebudget.Module(),
		financenetworth.Module(),
		financereview.Module(),
		financerecurring.Module(),
		financeperiod.Module(),
		financeretirement.Module(),
	)
}

// ModelModule wires the use cases that ask a model: how a month's spending went, and what
// expenses are on a picture, which are then noted as drafts. It has their Postgres repos,
// and the model of model, asked through the Claude API with its key. An app has it only
// when there is a key, and its pages ask only then. It needs FinanceModule, whose reports
// the figures are read from, BookkeepingModule, which notes the drafts, and a connection
// that writes. A test supplies an advisor of its own instead (ModelModuleWith).
func ModelModule(model config.Advisor) fx.Option {
	return ModelModuleWith(financeclaude.New(financeclaude.URL, model.Key, model.Model))
}

// ModelModuleWith is ModelModule with the model that is given. What each call costs is kept,
// at the prices of the Claude API.
func ModelModuleWith(model financeadvisor.Advisor) fx.Option {
	return fx.Module("model",
		fx.Provide(
			fx.Annotate(financepg.NewAnalysisRepo, fx.As(new(financerepo.AnalysisRepo))),
			fx.Annotate(financepg.NewScanRepo, fx.As(new(financerepo.ScanRepo))),
			fx.Annotate(financepg.NewModelCallRepo, fx.As(new(financerepo.ModelCallRepo))),
			func(calls financerepo.ModelCallRepo, clk financeclock.Clock, logger *slog.Logger) financeadvisor.Advisor {
				return financemodelcost.NewMeter(model, financeclaude.Cost, calls, clk, logger)
			},
		),
		financemodelcost.Module(),
		financeanalysis.Module(),
		financescan.Module(),
	)
}

// invoiceClock is who the fetches that nobody asked for are noted as asked by.
const invoiceClock = "schedule"

// invoiceTimes are when the invoices are fetched without being asked for.
type invoiceTimes struct {
	// first is how long after the app started the first time is: after what else starts
	// with it. every is how long after a fetch the next is, and again how long after one
	// that found another still at it, which may be one that a restart left behind and is
	// read as interrupted only after a while.
	first, every, again time.Duration
}

var invoicesByTheClock = invoiceTimes{first: time.Minute, every: 6 * time.Hour, again: 15 * time.Minute}

// InvoiceModule wires the use cases that fetch the owner's invoices from 發票存摺 with its
// key and note each new one as a draft, and has them fetched every few hours while the app
// runs. An app has it only when there is a key. It needs ModelModule, whose model tells
// the category of an invoice, BookkeepingModule, which notes the drafts, and a connection
// that writes. A test supplies a source of its own instead (InvoiceModuleWith).
func InvoiceModule(source config.Invoices) fx.Option {
	return fx.Options(
		InvoiceModuleWith(financeinvos.New(financeinvos.URL, source.Key), financeinvoice.Settings{Account: source.Account, Since: source.Since}),
		fx.Invoke(func(lc fx.Lifecycle, fetch financeusecase.FetchInvoices, last financeusecase.GetInvoiceFetch, logger *slog.Logger) {
			// An app whose database has no place for the invoices does not start: every
			// overview would fail for it, and every fetch.
			lc.Append(fx.Hook{OnStart: func(ctx context.Context) error {
				if _, err := last.GetInvoiceFetch(ctx); err != nil {
					return fmt.Errorf("the invoices are set to be fetched and cannot be read; when the migration that makes their tables was not applied, apply it (`make record-migrate`): %w", err)
				}
				return nil
			}})
			fetchInvoicesByTheClock(lc, fetch, invoicesByTheClock, logger)
		}),
	)
}

// InvoiceModuleWith is InvoiceModule with the source that is given, and no clock.
func InvoiceModuleWith(source financeinvoices.Source, settings financeinvoice.Settings) fx.Option {
	return fx.Module("invoice",
		fx.Provide(
			fx.Annotate(financepg.NewInvoiceRepo, fx.As(new(financerepo.InvoiceRepo))),
			func() financeinvoices.Source { return source },
			func() financeinvoice.Settings { return settings },
		),
		financeinvoice.Module(),
	)
}

// fetchInvoicesByTheClock has the invoices fetched a while after the app starts and every
// few hours after, until it stops. A fetch that is refused, as one more than a day may
// have, is logged and left: the next comes by itself. One that finds another still at it
// comes again sooner.
func fetchInvoicesByTheClock(lc fx.Lifecycle, fetch financeusecase.FetchInvoices, times invoiceTimes, logger *slog.Logger) {
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go func() {
				defer close(done)
				wait := time.NewTimer(times.first)
				defer wait.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-wait.C:
					}
					next := times.every
					out, err := fetch.FetchInvoices(ctx, financeusecase.FetchInvoicesInput{Actor: invoiceClock, Scheduled: true})
					switch {
					case err != nil && ctx.Err() == nil:
						logger.Warn("invoices: not fetched by the clock", "err", err)
					case err == nil && out.Already:
						next = times.again
					}
					wait.Reset(next)
				}
			}()
			return nil
		},
		OnStop: func(ctx context.Context) error {
			stop()
			select {
			case <-done:
			case <-ctx.Done():
			}
			return nil
		},
	})
}

// BookkeepingModule wires the MCP tools of the finance context and the use cases
// behind them. They keep the owner's words in the inbox and get exchange rates from
// outside, so the app must include InboxModule and FinanceModule too, and provide a
// financerate.Source (RateModule).
func BookkeepingModule() fx.Option {
	return fx.Module("bookkeeping",
		fx.Provide(fx.Annotate(newBookkeepingRegistrar, fx.ResultTags(registrarGroup))),
		financebookkeeping.Module(),
	)
}

// bookkeepingPorts are financemcp.Ports as Fx fills them in.
type bookkeepingPorts struct {
	fx.In

	Context  financeusecase.GetBookkeepingContext
	Expense  financeusecase.NoteExpense
	Income   financeusecase.NoteIncome
	Transfer financeusecase.NoteTransfer
	Exchange financeusecase.NoteExchange
	Dealing  financeusecase.NoteDealing
	Reward   financeusecase.NoteReward
	Drafts   financeusecase.ListNotedDrafts
	Confirm  financeusecase.ConfirmNotedDrafts
	Discard  financeusecase.DiscardNotedDraft
	Find     financeusecase.FindTransactions
	Void     financeusecase.VoidNotedTransaction

	Reconcile     financeusecase.NoteReconciliation
	Balances      financeusecase.GetNamedBalances
	Dealings      financeusecase.GetNamedDealings
	Budgets       financeusecase.GetNamedBudgets
	AreaBudget    financeusecase.SetNamedAreaBudget
	ProjectBudget financeusecase.SetNamedProjectBudget
	Project       financeusecase.StartProject

	Trade        financeusecase.NoteTrade
	Shares       financeusecase.NoteShareChange
	Instrument   financeusecase.AddInstrument
	Account      financeusecase.AddAccount
	Change       financeusecase.ChangeAccount
	NetWorth     financeusecase.GetNetWorth
	Institutions financeusecase.ListInstitutions
	Investments  financeusecase.GetInvestments
	Review       financeusecase.GetMonthlyReview

	Compare      financeusecase.CompareStatement
	PostingDates financeusecase.SetPostingDates

	SetCharge    financeusecase.SetNamedCharge
	StopCharge   financeusecase.StopNamedCharge
	Charges      financeusecase.GetNamedCharges
	RecordCharge financeusecase.RecordCharge
	SettleCharge financeusecase.SettleNamedCharge

	Cost     financeusecase.SetNamedCost
	Goal     financeusecase.SetGoal
	Mix      financeusecase.SetTargetMix
	CashFlow financeusecase.GetCashFlow

	Clock financeclock.Clock
}

func newBookkeepingRegistrar(p bookkeepingPorts) mcpserver.Registrar {
	return financemcp.NewRegistrar(financemcp.Ports{
		Context: p.Context, Expense: p.Expense, Income: p.Income, Transfer: p.Transfer, Exchange: p.Exchange,
		Dealing: p.Dealing, Reward: p.Reward, Drafts: p.Drafts, Confirm: p.Confirm, Discard: p.Discard,
		Find: p.Find, Void: p.Void, Reconcile: p.Reconcile, Balances: p.Balances, Dealings: p.Dealings,
		Budgets: p.Budgets, AreaBudget: p.AreaBudget, ProjectBudget: p.ProjectBudget, Project: p.Project,
		Trade: p.Trade, Shares: p.Shares, Instrument: p.Instrument, Account: p.Account, Change: p.Change, NetWorth: p.NetWorth, Institutions: p.Institutions, Investments: p.Investments, Review: p.Review, Now: p.Clock.Now,
		Compare: p.Compare, PostingDates: p.PostingDates,
		SetCharge: p.SetCharge, StopCharge: p.StopCharge, Charges: p.Charges, RecordCharge: p.RecordCharge, SettleCharge: p.SettleCharge,
		Cost: p.Cost, Goal: p.Goal, Mix: p.Mix, CashFlow: p.CashFlow,
	})
}

// RateModule provides the exchange rates and the prices, which come over the internet:
// those of the central bank of Taiwan, those of Binance for crypto, and those of Yahoo for stocks. The prices are kept
// in memory for a while, and in the database, which answers when a source fails: so it needs FinanceModule and the
// config. A program whose connection only reads (config.ReadOnly) reads what was kept and keeps nothing. A test
// supplies sources of its own instead.
func RateModule() fx.Option {
	bank := financerateout.NewFrankfurter(financerateout.FrankfurterURL)
	return fx.Provide(
		func() financerate.Source { return bank },
		func(cfg config.Config, clk financeclock.Clock, store financerateout.Store, logger *slog.Logger) financerate.History {
			if cfg.ReadOnly {
				store = financerateout.Reading(store)
			}
			rates := financerateout.NewShared(bank, clk.Now, logger)
			market := financerateout.NewMarket(rates, financerateout.BinanceURL, financerateout.NewYahoo(financerateout.YahooURL))
			return financerateout.NewCached(financerateout.NewKept(market, store, logger), clk.Now, logger)
		},
	)
}

// ImporterModule wires the importer context: the adapters that read the MOZE export,
// the mapping and the rates, and its use cases. The use cases that work on the
// ledger need CatalogModule, FinanceModule and the pool, which InfraModule provides,
// and the *time.Location of the application; planning needs none of them, so
// `import moze plan` runs with no database at all.
func ImporterModule() fx.Option {
	return fx.Module("importer",
		fx.Provide(
			fx.Annotate(importerfile.NewMozeCSV, fx.As(new(importersource.Source))),
			fx.Annotate(importerfile.NewMappingYAML, fx.As(new(importermapping.Store))),
			fx.Annotate(importerfile.NewRatesCSV, fx.As(new(importerrates.Store))),
		),
		moze.Module(),
	)
}

// MCPModule provides the MCP server registry, fed by the registrar of every
// context that is part of the app.
func MCPModule() fx.Option {
	return fx.Provide(fx.Annotate(
		func(registrars []mcpserver.Registrar) *mcpserver.Registry {
			return mcpserver.NewRegistry("maxos", registrars)
		},
		fx.ParamTags(registrarGroup),
	))
}

// AccessModule provides the Cloudflare Access verifier that guards the HTTP
// endpoint. It needs the Access settings in config.Config.
func AccessModule() fx.Option {
	return fx.Provide(newAccessVerifier)
}

func newAccessVerifier(cfg config.Config, logger *slog.Logger) (*cfaccess.Verifier, error) {
	return cfaccess.NewVerifier(cfg.AccessTeamDomain, cfg.AccessAUD, logger)
}

// runOnce starts app, whose OnStart hooks do the command's work, and then stops
// it.
func runOnce(ctx context.Context, app *fx.App) error {
	if err := app.Start(ctx); err != nil {
		return err
	}
	return stopApp(app)
}

// runUntilStopped starts app and blocks until it is told to stop, by SIGINT or
// SIGTERM or by a component calling fx.Shutdowner, and then stops it.
func runUntilStopped(app *fx.App) error {
	startCtx, cancel := context.WithTimeout(context.Background(), app.StartTimeout())
	defer cancel()
	if err := app.Start(startCtx); err != nil {
		return err
	}

	sig := <-app.Wait()
	if err := stopApp(app); err != nil {
		return err
	}
	if sig.ExitCode != 0 {
		return fmt.Errorf("stopped because a component failed (exit code %d); see the log above", sig.ExitCode)
	}
	return nil
}

func stopApp(app *fx.App) error {
	ctx, cancel := context.WithTimeout(context.Background(), app.StopTimeout())
	defer cancel()
	return app.Stop(ctx)
}
