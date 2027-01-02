// Package web is the inbound web adapter of the finance context: the pages that show
// what the ledger holds, for reading. It only turns a request into a call of a use
// case and the answer into a page: the figures are the use cases', and what a page
// adds is how they are laid out, named and written. It depends on the in-ports of
// the finance context, of the catalog for the names of areas, projects and parties,
// and on pkg/webserver, which serves the pages behind the guard.
//
// Every page is read-only but those that take a form, which are there only when the site
// takes forms (see expense.go for the ones that note and confirm), and issues a fixed
// number of calls whatever number of rows it shows: the lists that name what a row points at are read once each, and
// the rows themselves come from one call.
package web

import (
	"embed"
	"sync"
	"time"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

//go:embed templates/*.gohtml
var templateFS embed.FS

// Ports are the use cases the pages call, and the clock that says what day it is.
// The app fills it (cmd/web.go): the adapter only takes what it is given, as the
// registrar of the MCP tools does.
type Ports struct {
	// Clock is the only source of today: it is what makes a month "this month", and
	// the timezone it is read in is the one dates are shown in.
	Clock clock.Clock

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

	// What the page that notes an expense calls. The page is there only on a site that
	// takes forms (webserver.Site.Writes), whether these are given or not; they may be
	// nil in an app that has no bookkeeping use cases, as view.
	NoteExpense        usecase.NoteExpense
	NoteIncome         usecase.NoteIncome
	NoteTransfer       usecase.NoteTransfer
	ListNotedDrafts    usecase.ListNotedDrafts
	ConfirmNotedDrafts usecase.ConfirmNotedDrafts
	DiscardNotedDraft  usecase.DiscardNotedDraft

	// What the page of the rules of the accounts calls, on the same terms. With them the
	// form of an expense asks whether it was bought abroad, when a rule has a fee for it.
	SetAccountRule    usecase.SetAccountRule
	GetAccountRules   usecase.GetAccountRules
	RemoveAccountRule usecase.RemoveAccountRule
	SwitchAccountFee  usecase.SwitchAccountFee

	// What the answers of a recurring charge that is due call, on the same terms. The page
	// of the charges is there without them, and takes no answers then.
	RecordCharge          usecase.RecordCharge
	SettleRecurringCharge usecase.SettleRecurringCharge
	StopRecurringCharge   usecase.StopRecurringCharge

	// What the pages that ask a model about a month's spending call. They are there only
	// on a site that takes forms, and only when these are given, which an app does when
	// it has a key of the model.
	RequestAnalysis usecase.RequestAnalysis
	GetAnalysis     usecase.GetAnalysis
	ListAnalyses    usecase.ListAnalyses

	// What the pages that give a picture to a model call, on the same terms.
	RequestScan usecase.RequestScan
	GetScan     usecase.GetScan
	// GetScanPicture and ListScanPictures have the pictures that drafts were read off, and
	// MoveScanDraft keeps one with the draft that its draft was changed into.
	GetScanPicture   usecase.GetScanPicture
	ListScanPictures usecase.ListScanPictures
	MoveScanDraft    usecase.MoveScanDraft

	// What the page of what asking the model cost calls, on the same terms, and the pages
	// of what it was asked for.
	GetModelCosts usecase.GetModelCosts
	GetModelCost  usecase.GetModelCost

	// What the page of the invoices calls, on the same terms; an app has them when it
	// has a key of where the invoices are kept as well.
	FetchInvoices   usecase.FetchInvoices
	GetInvoices     usecase.GetInvoices
	GetInvoiceFetch usecase.GetInvoiceFetch
	// GetLikelyTwice tells of the drafts of invoices that may be there already.
	GetLikelyTwice usecase.GetLikelyTwice
	// MoveInvoice keeps an invoice with the draft that its draft was changed into.
	MoveInvoice usecase.MoveInvoice
}

// handlers are the pages, which share the use cases they call.
type handlers struct {
	p Ports
	// fitting lets one picture at a time be made fit to send: it takes memory by the
	// pixels of the picture.
	fitting chan struct{}
	// notedAt is the page that the noted drafts are confirmed on, and empty on a site
	// that has none: one that does not write.
	notedAt string
	// answers is whether the page of the recurring charges takes answers, and answering
	// lets one at a time be taken.
	answers   bool
	answering sync.Mutex
}

// NewRegistrar returns the registrar that adds the pages of the finance context to
// the site: the dashboard, the overview, the accounts, the transactions, the statements of cards, the
// budgets, the spending, the recurring charges, the rewards, the net worth, the cash flow, the investments and the review of a month.
func NewRegistrar(p Ports) webserver.Registrar {
	h := &handlers{p: p, fitting: make(chan struct{}, 1)}
	return func(site *webserver.Site) {
		site.Templates(templateFS, "templates/*.gohtml")

		// The first five are the tabs of a phone (webserver's navMain): with the pages that
		// write they are 記帳, 圖片記帳, 確認草稿, 總覽 and 交易, as the user asked
		// (2026-12-31). The rest is under four headings, by what a page is looked at for
		// (the user, 2026-12-31: a row of every page is too many to pick from).
		site.Nav(webserver.NavItem{Order: 4, Key: navOverview, Label: "總覽", Href: "/app/", Icon: "home"})
		site.Nav(webserver.NavItem{Order: 5, Key: navTransactions, Label: "交易", Href: "/app/transactions", Icon: "list"})
		site.Nav(webserver.NavItem{Order: 10, Key: navDashboard, Label: "儀表板", Href: dashboardHref, Icon: "bars", Group: groupReports})
		site.Nav(webserver.NavItem{Order: 11, Key: navReview, Label: "月回顧", Href: "/app/review", Icon: "calendar", Group: groupReports})
		site.Nav(webserver.NavItem{Order: 12, Key: navSpending, Label: "支出", Href: "/app/spending", Icon: "pie", Group: groupReports})
		site.Nav(webserver.NavItem{Order: 20, Key: navAccounts, Label: "帳戶", Href: accountsHref, Icon: "wallet", Group: groupHoldings})
		site.Nav(webserver.NavItem{Order: 21, Key: navNetWorth, Label: "淨資產", Href: "/app/networth", Icon: "trend", Group: groupHoldings})
		site.Nav(webserver.NavItem{Order: 22, Key: navCashFlow, Label: "現金流", Href: "/app/cashflow", Icon: "flow", Group: groupHoldings})
		site.Nav(webserver.NavItem{Order: 23, Key: navInvestments, Label: "投資", Href: "/app/investments", Icon: "candles", Group: groupHoldings})
		site.Nav(webserver.NavItem{Order: 30, Key: navCards, Label: "信用卡帳單", Href: "/app/cards", Icon: "card", Group: groupBills})
		site.Nav(webserver.NavItem{Order: 31, Key: navBudgets, Label: "預算", Href: "/app/budgets", Icon: "target", Group: groupBills})
		site.Nav(webserver.NavItem{Order: 32, Key: navRecurring, Label: "固定扣款", Href: recurringHref, Icon: "repeat", Group: groupBills})
		site.Nav(webserver.NavItem{Order: 33, Key: navRewards, Label: "回饋", Href: "/app/rewards", Icon: "gift", Group: groupBills})

		site.Get("/app/{$}", h.overview)
		site.Get(accountsHref, h.accounts)
		site.Get(dashboardHref, h.dashboard)
		site.Get("/app/transactions", h.transactions)
		site.Get("/app/transactions/{id}", h.transaction)
		site.Get("/app/cards", h.cards)
		site.Get("/app/cards/{account}", h.card)
		site.Get("/app/budgets", h.budgets)
		site.Get("/app/spending", h.spending)
		site.Get(recurringHref, h.recurring)
		site.Get("/app/rewards", h.rewards)
		site.Get("/app/networth", h.netWorth)
		site.Get("/app/cashflow", h.cashFlow)
		site.Get("/app/review", h.review)
		site.Get("/app/investments", h.investments)

		if site.Writes() && p.NoteExpense != nil && p.NoteIncome != nil && p.NoteTransfer != nil && p.ListNotedDrafts != nil && p.ConfirmNotedDrafts != nil && p.DiscardNotedDraft != nil {
			site.Nav(webserver.NavItem{Order: 1, Key: navExpense, Label: "記帳", Href: expenseHref, Icon: "pen"})
			site.Nav(webserver.NavItem{Order: 3, Key: navNoted, Label: "確認草稿", Href: notedHref, Icon: "check"})
			site.Get(expenseHref, h.expenseForm)
			site.Get(notedHref, h.noted)
			h.notedAt = notedHref
			site.Post("/app/expenses", h.noteEntry)
			site.Post("/app/expenses/confirm", h.confirmListed)
			site.Post("/app/expenses/{id}/confirm", h.confirmNoted)
			site.Post("/app/expenses/{id}/discard", h.discardNoted)
		}
		if site.Writes() && h.answersRecurring() {
			h.answers = true
			site.Post(recurringHref+"/cancel", h.cancelCharge)
			site.Post(recurringHref+"/{charge}/{day}/charged", h.answered(h.wasCharged, nil))
			site.Post(recurringHref+"/{charge}/{day}/link", h.answered(h.isExpense, nil))
			site.Post(recurringHref+"/{charge}/{day}/skip", h.answered(h.wasNotCharged, nil))
			site.Post(recurringHref+"/{charge}/{day}/cancel", h.answered(h.isCancelled, h.stop))
		}
		if site.Writes() && p.SetAccountRule != nil && p.GetAccountRules != nil && p.RemoveAccountRule != nil && p.SwitchAccountFee != nil {
			site.Nav(webserver.NavItem{Order: 42, Key: navRules, Label: "規則", Href: rulesHref, Icon: "sliders", Group: groupSources})
			site.Get(rulesHref, h.rules)
			site.Post(rulesHref, h.setRule)
			site.Post(rulesHref+"/{account}/remove", h.removeRule)
			site.Post(rulesHref+"/{account}/fee", h.switchFee)
		}
		if site.Writes() && p.RequestAnalysis != nil && p.GetAnalysis != nil && p.ListAnalyses != nil {
			site.Nav(webserver.NavItem{Order: 13, Key: navAnalyses, Label: "分析", Href: analysesHref, Icon: "spark", Group: groupReports})
			site.Get(analysesHref, h.analyses)
			site.Post(analysesHref, h.requestAnalysis)
			site.Get(analysesHref+"/{id}", h.analysis)
		}
		if site.Writes() && p.RequestScan != nil && p.GetScan != nil {
			site.Nav(webserver.NavItem{Order: 2, Key: navScan, Label: "圖片記帳", Href: scanNewHref, Icon: "camera"})
			site.Get(scanNewHref, h.scanNew)
			site.PostFiles(scansHref, maxUpload, h.requestScan)
			site.PostBody(shortcutHref, maxUpload, h.shortcutScan)
			site.Get(scansHref+"/{id}", h.scan)
			if p.GetScanPicture != nil {
				site.GetFile(scansHref+"/{id}/picture", h.scanPicture)
			}
		}
		if site.Writes() && p.GetModelCosts != nil {
			site.Nav(webserver.NavItem{Order: 43, Key: navCosts, Label: "AI 花費", Href: costsHref, Icon: "coins", Group: groupSources})
			site.Get(costsHref, h.costs)
		}
		if site.Writes() && p.FetchInvoices != nil && p.GetInvoices != nil && p.GetInvoiceFetch != nil {
			site.Nav(webserver.NavItem{Order: 40, Key: navInvoices, Label: "發票", Href: invoicesHref, Icon: "receipt", Group: groupSources})
			site.Get(invoicesHref, h.invoices)
			site.Post(invoicesHref+"/fetch", h.fetchInvoices)
		}
	}
}

// The headings of the navigation past the tabs.
const (
	groupReports  = "報表"
	groupHoldings = "帳戶與投資"
	groupBills    = "帳單與預算"
	groupSources  = "資料與規則"
)

// The keys of the navigation.
const (
	navDashboard    = "dashboard"
	navOverview     = "overview"
	navAccounts     = "accounts"
	navTransactions = "transactions"
	navCards        = "cards"
	navBudgets      = "budgets"
	navSpending     = "spending"
	navInvestments  = "investments"
	navReview       = "review"
	navNetWorth     = "networth"
	navRewards      = "rewards"
	navRecurring    = "recurring"
	navCashFlow     = "cashflow"
	navExpense      = "expense"
	navNoted        = "noted"
	navAnalyses     = "analyses"
	navScan         = "scan"
	navInvoices     = "invoices"
	navRules        = "rules"
	navCosts        = "costs"
)

// today is the day it is for the user, as a date at midnight UTC.
func (h *handlers) today() time.Time {
	return model.DateOf(h.p.Clock.Now())
}

// location is the timezone of the user, which moments are shown in.
func (h *handlers) location() *time.Location {
	return h.p.Clock.Now().Location()
}
