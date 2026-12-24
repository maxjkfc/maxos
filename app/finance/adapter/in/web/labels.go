package web

import (
	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
)

// What the pages call things: the words of CONTEXT.md, never the ones it says to
// avoid. A value that is not known is shown as it is, which is a reminder to add
// it here and not a page that fails.

// option is a value of a filter and what it is called.
type option struct {
	Value string
	Label string
}

// kindOptions are the kinds of a transaction, in the order the glossary names them,
// with the opening balance, which the glossary does not, last. They are what the
// filter of the list offers.
var kindOptions = []option{
	{string(model.KindExpense), "支出"},
	{string(model.KindIncome), "收入"},
	{string(model.KindTransfer), "轉帳"},
	{string(model.KindExchange), "換匯"},
	{string(model.KindTrade), "買賣"},
	{string(model.KindShareChange), "配股與分割"},
	{string(model.KindReward), "回饋"},
	{string(model.KindDealing), "往來增減"},
	{string(model.KindInstalment), "分期"},
	{string(model.KindReconciliation), "對帳"},
	{string(model.KindOpening), "期初餘額"},
}

// statusOptions are the statuses of a transaction.
var statusOptions = []option{
	{string(model.StatusDraft), "草稿"},
	{string(model.StatusConfirmed), "已確認"},
	{string(model.StatusVoid), "已作廢"},
}

func labelOf(options []option, value string) string {
	for _, o := range options {
		if o.Value == value {
			return o.Label
		}
	}
	return value
}

func kindLabel(kind string) string     { return labelOf(kindOptions, kind) }
func statusLabel(status string) string { return labelOf(statusOptions, status) }

// accountKindLabel is what an account of that kind is.
func accountKindLabel(kind string) string {
	switch model.AccountKind(kind) {
	case model.AccountKindCash:
		return "現金"
	case model.AccountKindBank:
		return "銀行戶頭"
	case model.AccountKindCard:
		return "信用卡"
	case model.AccountKindExchange:
		return "交易所"
	case model.AccountKindBrokerage:
		return "投資帳戶"
	case model.AccountKindWallet:
		return "錢包"
	case model.AccountKindLoan:
		return "貸款"
	default:
		return kind
	}
}

// netWorthClassLabel is what a sort of thing that is held is called.
func netWorthClassLabel(class usecase.NetWorthClass) string {
	switch class {
	case usecase.NetWorthClassBase:
		return "本位幣"
	case usecase.NetWorthClassForeign:
		return "外幣"
	case usecase.NetWorthClassCrypto:
		return "加密貨幣"
	case usecase.NetWorthClassStock:
		return "股票"
	case usecase.NetWorthClassFund:
		return "基金"
	default:
		return string(class)
	}
}

// instrumentKindLabel is what an instrument of that kind is.
func instrumentKindLabel(kind string) string {
	switch model.InstrumentKind(kind) {
	case model.InstrumentKindStock:
		return "股票"
	case model.InstrumentKindFund:
		return "基金"
	case model.InstrumentKindCrypto:
		return "加密貨幣"
	default:
		return ""
	}
}
