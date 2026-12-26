package bookkeeping

import (
	"go.uber.org/fx"

	catalogusecase "github.com/maxjkfc/maxos/app/catalog/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/clock"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/rate"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/repo"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/out/tx"
	inboxusecase "github.com/maxjkfc/maxos/app/inbox/usecase/port/in/usecase"
)

// Deps are what the use cases are made of: the inbox, the ledger, the lists that names
// are looked up in, the exchange rates and the clock.
type Deps struct {
	fx.In

	Capture inboxusecase.Capture

	Transactions      repo.TransactionRepo
	RecordExpense     usecase.RecordExpense
	RecordIncome      usecase.RecordIncome
	RecordTransfer    usecase.RecordTransfer
	RecordExchange    usecase.RecordExchange
	RecordTrade       usecase.RecordTrade
	RecordShareChange usecase.RecordShareChange
	RecordDealing     usecase.RecordDealing
	RecordReward      usecase.RecordReward
	GetTransaction    usecase.GetTransaction
	ListTransactions  usecase.ListTransactions
	Confirm           usecase.ConfirmTransactions
	Discard           usecase.DiscardDraft
	Void              usecase.VoidTransaction
	GetBalances       usecase.GetBalances
	GetDealings       usecase.GetDealings
	Reconcile         usecase.Reconcile
	GetLastReconciled usecase.GetLastReconciled
	SetPostingDate    usecase.SetPostingDate

	SaveRecurringCharge   usecase.SaveRecurringCharge
	StopRecurringCharge   usecase.StopRecurringCharge
	GetRecurringCharges   usecase.GetRecurringCharges
	SettleRecurringCharge usecase.SettleRecurringCharge

	GetAreaBudgets      usecase.GetAreaBudgets
	GetProjectBudgets   usecase.GetProjectBudgets
	SetAreaBudget       usecase.SetAreaBudget
	SetProjectBudget    usecase.SetProjectBudget
	RemoveProjectBudget usecase.RemoveProjectBudget

	CreateProject          catalogusecase.CreateProject
	SetProjectActivePeriod catalogusecase.SetProjectActivePeriod

	ListAccounts   usecase.ListAccounts
	CreateAccount  usecase.CreateAccount
	RenameAccount  usecase.RenameAccount
	ArchiveAccount usecase.ArchiveAccount

	SetAccountStatementDays usecase.SetAccountStatementDays
	ListInstitutions        usecase.ListInstitutions
	CreateInstitution       usecase.CreateInstitution
	ListCategories          usecase.ListCategories
	ListInstruments         usecase.ListInstruments
	CreateInstrument        usecase.CreateInstrument
	ListAreas               catalogusecase.ListAreas
	ListProjects            catalogusecase.ListProjects
	ListParties             catalogusecase.ListParties
	ListTags                catalogusecase.ListTags

	SetCostBasis usecase.SetCostBasis

	GetImportRetirement usecase.GetImportRetirement

	// Rules are the rules of the accounts and what was noted by them; Tx has the writes
	// of one rule made together.
	Rules repo.RuleRepo
	Tx    tx.Transactor

	Rates  rate.Source
	Prices rate.History
	Clock  clock.Clock
}

// New returns the bookkeeping use cases.
func New(d Deps) *Service { return &Service{d: d} }

// Module provides the use cases to the Fx graph, all backed by one Service.
func Module() fx.Option {
	return fx.Provide(fx.Annotate(New,
		fx.As(new(usecase.NoteExpense)),
		fx.As(new(usecase.NoteIncome)),
		fx.As(new(usecase.NoteTransfer)),
		fx.As(new(usecase.NoteExchange)),
		fx.As(new(usecase.NoteTrade)),
		fx.As(new(usecase.NoteShareChange)),
		fx.As(new(usecase.AddInstrument)),
		fx.As(new(usecase.AddAccount)),
		fx.As(new(usecase.ChangeAccount)),
		fx.As(new(usecase.NoteDealing)),
		fx.As(new(usecase.NoteReward)),
		fx.As(new(usecase.VoidNotedTransaction)),
		fx.As(new(usecase.FindTransactions)),
		fx.As(new(usecase.NoteReconciliation)),
		fx.As(new(usecase.CompareStatement)),
		fx.As(new(usecase.SetPostingDates)),
		fx.As(new(usecase.SetNamedCost)),
		fx.As(new(usecase.SetNamedCharge)),
		fx.As(new(usecase.StopNamedCharge)),
		fx.As(new(usecase.GetNamedCharges)),
		fx.As(new(usecase.RecordCharge)),
		fx.As(new(usecase.SettleNamedCharge)),
		fx.As(new(usecase.GetNamedBalances)),
		fx.As(new(usecase.GetNamedDealings)),
		fx.As(new(usecase.GetNamedBudgets)),
		fx.As(new(usecase.SetNamedAreaBudget)),
		fx.As(new(usecase.SetNamedProjectBudget)),
		fx.As(new(usecase.StartProject)),
		fx.As(new(usecase.ListNotedDrafts)),
		fx.As(new(usecase.ConfirmNotedDrafts)),
		fx.As(new(usecase.DiscardNotedDraft)),
		fx.As(new(usecase.GetBookkeepingContext)),
		fx.As(new(usecase.SetAccountRule)),
		fx.As(new(usecase.GetAccountRules)),
		fx.As(new(usecase.RemoveAccountRule)),
		fx.As(new(usecase.SwitchAccountFee)),
	))
}
