package cmd

import (
	"log/slog"

	"go.uber.org/fx"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	financeweb "github.com/maxjkfc/maxos/app/finance/adapter/in/web"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	financeclock "github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// webRegistrarGroup is the Fx value group that collects the page registrar of every
// context, as registrarGroup does for the MCP tools. Adding a context's pages to the
// site means providing its registrar into this group.
const webRegistrarGroup = `group:"web.registrars"`

// WebModule provides the registry of the pages under /app/, fed by the registrar of
// every context that has pages. The pages call the use cases of the contexts, so the
// app must include CatalogModule and FinanceModule too; they tell today by the clock
// that InfraModule provides, and get prices from the rate.History of RateModule.
func WebModule() fx.Option {
	return fx.Provide(
		fx.Annotate(newFinanceWebRegistrar, fx.ResultTags(webRegistrarGroup)),
		fx.Annotate(newWebRegistry, fx.ParamTags(``, webRegistrarGroup)),
	)
}

func newWebRegistry(logger *slog.Logger, registrars []webserver.Registrar) *webserver.Registry {
	return webserver.NewRegistry(logger, registrars)
}

// financeWebPorts is what the pages of the finance context call, as Fx fills it: the
// use cases of the finance and catalog contexts, and the clock. The adapter takes
// the same list as a plain struct (financeweb.Ports), so that it does not know Fx.
type financeWebPorts struct {
	fx.In

	Clock financeclock.Clock

	GetPreviewBalances    usecase.GetPreviewBalances
	GetDealings           usecase.GetDealings
	GetLastReconciled     usecase.GetLastReconciled
	ListTransactions      usecase.ListTransactions
	GetTransaction        usecase.GetTransaction
	GetInstalmentPlan     usecase.GetInstalmentPlan
	ListInstalmentPlans   usecase.ListInstalmentPlans
	GetCardStatement      usecase.GetCardStatement
	ListCardStatements    usecase.ListCardStatements
	GetAreaBudgets        usecase.GetAreaBudgets
	GetProjectBudgets     usecase.GetProjectBudgets
	GetSpending           usecase.GetSpending
	GetSpendingTrend      usecase.GetSpendingTrend
	GetRewards            usecase.GetRewards
	GetUse                usecase.GetUse
	GetNetWorth           usecase.GetNetWorth
	GetInvestments        usecase.GetInvestments
	GetMonthlyReview      usecase.GetMonthlyReview
	GetSpendingComparison usecase.GetSpendingComparison
	GetDraftSummary       usecase.GetDraftSummary
	GetRecurringCharges   usecase.GetRecurringCharges
	GetCashFlow           usecase.GetCashFlow
	GetPeriodReport       usecase.GetPeriodReport

	ListAccounts     usecase.ListAccounts
	ListInstitutions usecase.ListInstitutions
	ListInstruments  usecase.ListInstruments
	ListCategories   usecase.ListCategories

	ListAreas    catalogusecase.ListAreas
	ListProjects catalogusecase.ListProjects
	ListParties  catalogusecase.ListParties
	ListTags     catalogusecase.ListTags

	// Only an app that has BookkeepingModule provides these. They are not what puts the
	// page that notes an expense on a site: that is whether its pages take forms, which
	// serve, that has these, does not.
	NoteExpense        usecase.NoteExpense        `optional:"true"`
	NoteIncome         usecase.NoteIncome         `optional:"true"`
	NoteTransfer       usecase.NoteTransfer       `optional:"true"`
	ListNotedDrafts    usecase.ListNotedDrafts    `optional:"true"`
	ConfirmNotedDrafts usecase.ConfirmNotedDrafts `optional:"true"`
	DiscardNotedDraft  usecase.DiscardNotedDraft  `optional:"true"`
	SetAccountRule     usecase.SetAccountRule     `optional:"true"`
	GetAccountRules    usecase.GetAccountRules    `optional:"true"`
	RemoveAccountRule  usecase.RemoveAccountRule  `optional:"true"`
	SwitchAccountFee   usecase.SwitchAccountFee   `optional:"true"`
	RecordCharge       usecase.RecordCharge       `optional:"true"`

	SettleRecurringCharge usecase.SettleRecurringCharge
	StopRecurringCharge   usecase.StopRecurringCharge

	// Only an app that has ModelModule provides these.
	RequestAnalysis usecase.RequestAnalysis `optional:"true"`
	GetAnalysis     usecase.GetAnalysis     `optional:"true"`
	ListAnalyses    usecase.ListAnalyses    `optional:"true"`
	RequestScan     usecase.RequestScan     `optional:"true"`
	GetScan         usecase.GetScan         `optional:"true"`

	GetScanPicture   usecase.GetScanPicture   `optional:"true"`
	ListScanPictures usecase.ListScanPictures `optional:"true"`
	ShareScanPicture usecase.ShareScanPicture `optional:"true"`
	GetModelCosts    usecase.GetModelCosts    `optional:"true"`
	GetModelCost     usecase.GetModelCost     `optional:"true"`
	// Only an app that has InvoiceModule provides these.
	FetchInvoices   usecase.FetchInvoices   `optional:"true"`
	GetInvoices     usecase.GetInvoices     `optional:"true"`
	GetInvoiceFetch usecase.GetInvoiceFetch `optional:"true"`
	GetLikelyTwice  usecase.GetLikelyTwice  `optional:"true"`
	MoveInvoice     usecase.MoveInvoice     `optional:"true"`
}

func newFinanceWebRegistrar(p financeWebPorts) webserver.Registrar {
	return financeweb.NewRegistrar(financeweb.Ports{
		Clock:                 p.Clock,
		GetPreviewBalances:    p.GetPreviewBalances,
		GetDealings:           p.GetDealings,
		GetLastReconciled:     p.GetLastReconciled,
		ListTransactions:      p.ListTransactions,
		GetTransaction:        p.GetTransaction,
		GetInstalmentPlan:     p.GetInstalmentPlan,
		ListInstalmentPlans:   p.ListInstalmentPlans,
		GetCardStatement:      p.GetCardStatement,
		ListCardStatements:    p.ListCardStatements,
		GetAreaBudgets:        p.GetAreaBudgets,
		GetProjectBudgets:     p.GetProjectBudgets,
		GetSpending:           p.GetSpending,
		GetSpendingTrend:      p.GetSpendingTrend,
		GetRewards:            p.GetRewards,
		GetUse:                p.GetUse,
		GetNetWorth:           p.GetNetWorth,
		GetInvestments:        p.GetInvestments,
		GetMonthlyReview:      p.GetMonthlyReview,
		GetSpendingComparison: p.GetSpendingComparison,
		GetDraftSummary:       p.GetDraftSummary,
		GetRecurringCharges:   p.GetRecurringCharges,
		GetCashFlow:           p.GetCashFlow,
		GetPeriodReport:       p.GetPeriodReport,
		ListAccounts:          p.ListAccounts,
		ListInstitutions:      p.ListInstitutions,
		ListInstruments:       p.ListInstruments,
		ListCategories:        p.ListCategories,
		ListAreas:             p.ListAreas,
		ListProjects:          p.ListProjects,
		ListParties:           p.ListParties,
		ListTags:              p.ListTags,
		NoteExpense:           p.NoteExpense,
		NoteIncome:            p.NoteIncome,
		NoteTransfer:          p.NoteTransfer,
		ListNotedDrafts:       p.ListNotedDrafts,
		ConfirmNotedDrafts:    p.ConfirmNotedDrafts,
		DiscardNotedDraft:     p.DiscardNotedDraft,
		SetAccountRule:        p.SetAccountRule,
		GetAccountRules:       p.GetAccountRules,
		RemoveAccountRule:     p.RemoveAccountRule,
		SwitchAccountFee:      p.SwitchAccountFee,
		RecordCharge:          p.RecordCharge,
		SettleRecurringCharge: p.SettleRecurringCharge,
		StopRecurringCharge:   p.StopRecurringCharge,
		RequestAnalysis:       p.RequestAnalysis,
		GetAnalysis:           p.GetAnalysis,
		ListAnalyses:          p.ListAnalyses,
		RequestScan:           p.RequestScan,
		GetScan:               p.GetScan,
		GetScanPicture:        p.GetScanPicture,
		ListScanPictures:      p.ListScanPictures,
		ShareScanPicture:      p.ShareScanPicture,
		GetModelCosts:         p.GetModelCosts,
		GetModelCost:          p.GetModelCost,
		FetchInvoices:         p.FetchInvoices,
		GetInvoices:           p.GetInvoices,
		GetInvoiceFetch:       p.GetInvoiceFetch,
		GetLikelyTwice:        p.GetLikelyTwice,
		MoveInvoice:           p.MoveInvoice,
	})
}
