package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// discardWait is how long the draft that a change takes the place of is given to go.
const discardWait = 10 * time.Second

// moveWait is how long what a draft was noted from is given to go with the draft that it
// was changed into.
const moveWait = 5 * time.Second

// moveInvoice has the invoice that was noted as from, if there is one, noted as to. It
// is not what the change is for: one that is not moved is logged, and the page of the
// invoices tells it as one whose draft is gone.
func (h *handlers) moveInvoice(r *http.Request, from, to uuid.UUID) {
	if h.p.MoveInvoice == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), moveWait)
	defer cancel()
	if err := h.p.MoveInvoice.MoveInvoice(ctx, from, to); err != nil {
		slog.ErrorContext(r.Context(), "keep the invoice with the draft that its draft was changed into", "from", from, "to", to, "err", err)
	}
}

// sharePicture has the picture that from was read off, if it is kept, kept for to as well.
// What is not is logged: the change is made without.
func (h *handlers) sharePicture(r *http.Request, from, to uuid.UUID) {
	if h.p.ShareScanPicture == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), moveWait)
	defer cancel()
	if err := h.p.ShareScanPicture.ShareScanPicture(ctx, from, to); err != nil {
		slog.ErrorContext(r.Context(), "keep the picture for the draft that its draft was changed into", "from", from, "to", to, "err", err)
	}
}

// refusal is a form that noted nothing for a reason the one who filled it can put right:
// the form is shown again, filled as it was, and says which.
type refusal string

func (r refusal) Error() string { return "the form was refused: " + string(r) }

// What the form says it was refused for, by the parameter refused.
var refusedMessages = map[refusal]string{
	"form":      "表單不完整，這次沒有記下來。請再送一次。",
	"amount":    "金額要是大於 0 的數字，例如 120、1,250 或 85.5。請用半形數字，小數點用句點。",
	"date":      "日期要是 YYYY-MM-DD，例如 2026-11-14。",
	"choose":    "帳戶、類別與幣別都要選。",
	"same":      "轉出與轉入要是兩個不同的帳戶。",
	"ambiguous": "有兩個名稱只差大小寫或空白的帳戶、類別或領域，這裡分不出選的是哪一個。這筆請 AI 記。",
	"gone":      "選的帳戶、類別、幣別或領域已經不能用了。請再選一次。",
	"text":      "說明裡有不能存的字元。",
	"rate":      "查不到這一天的匯率，這筆外幣的沒有記下來。請稍後再試，或請 AI 記並給它台幣金額。",
	"decimals":  "金額的小數位數比這個幣別能有的多。",
	"small":     "金額太小，記不下來。",
	"sent":      "這張表單已經送過了。到「確認草稿」頁看有沒有那一筆，沒有的話再送一次。",
	"archived":  "選的帳戶或類別已經封存了。請再選一次。",
	"changed":   "要修改的那筆草稿已經不在了：可能剛才已經改好（看「確認草稿」頁），或已經確認、丟掉，或這裡改不了。這次沒有再記一筆。要記成新的一筆的話，再送一次。",
	"place":     "原本那筆的領域或專案已經不能用了，這裡改不了它。這筆請 AI 改。",
}

// fieldThen is the field of the button that sent the form, and thenConfirm its value
// when what the form notes is to be confirmed at once and not left a draft.
const (
	fieldThen   = "then"
	thenConfirm = "confirm"
)

// confirmWait is how long what a form noted is given to be confirmed, the form having
// asked for it.
const confirmWait = 10 * time.Second

// noteEntry notes what the form says as a draft. A form that the one who filled it can
// put right is shown again, filled as it was, and says what to put right.
func (h *handlers) noteEntry(r *http.Request) (string, error) {
	f := r.PostForm
	kind, known := entryKind(f.Get(fieldKind))
	if !known {
		kind = entryExpense
	}
	next, err := h.note(r, kind, known)
	var why refusal
	if !errors.As(err, &why) {
		return next, err
	}
	back := url.Values{fieldKind: {kind}, "refused": {string(why)}}
	// The key goes back too, unless it is what was refused: a key that noted before then
	// notes nothing more when the form is put right.
	if _, err := uuid.Parse(f.Get(fieldKey)); err == nil && why != "form" && why != "sent" {
		back.Set(fieldKey, f.Get(fieldKey))
	}
	// A form that was a change of a draft comes back as one, unless the draft is why it
	// was refused: then it comes back as a form that notes something new. It keeps its
	// key: when the draft is gone because this very form changed it a moment ago, sending
	// it once more notes nothing.
	if _, err := uuid.Parse(f.Get(fieldReplaces)); err == nil && why != "changed" {
		back.Set(fieldReplaces, f.Get(fieldReplaces))
	}
	for _, name := range []string{fieldAccount, fieldTo, fieldCategory, fieldCurrency, fieldAmount, fieldDate, fieldDescription, fieldArea, fieldForeign} {
		if value := f.Get(name); len(value) <= maxFieldLength {
			back.Set(name, value)
		}
	}
	return link(expenseHref, back), nil
}

func (h *handlers) note(r *http.Request, kind string, known bool) (string, error) {
	f := r.PostForm
	key, err := uuid.Parse(f.Get(fieldKey))
	if err != nil || !known {
		return "", refusal("form")
	}
	amount, ok := amountOf(f.Get(fieldAmount))
	if !ok {
		return "", refusal("amount")
	}
	day := h.today()
	if value := f.Get(fieldDate); value != "" {
		day, err = time.Parse(time.DateOnly, value)
		if err != nil || day.Year() < firstYear || day.Year() > lastYear {
			return "", refusal("date")
		}
	}
	account, to, category, currency := f.Get(fieldAccount), f.Get(fieldTo), f.Get(fieldCategory), f.Get(fieldCurrency)
	switch {
	case account == "" || currency == "", kind == entryTransfer && to == "", kind != entryTransfer && category == "":
		return "", refusal("choose")
	case kind == entryTransfer && account == to:
		return "", refusal("same")
	}
	// Left to the account, the currency is the one its card said: of a transfer, that of
	// the account it takes from. A form that says none of it (it was not made by the page)
	// is noted in what the account is used in the most now.
	if currency == currencyAuto {
		currency = ""
		for _, said := range f[fieldUsual] {
			if code, name, ok := strings.Cut(said, "|"); ok && name == account {
				currency = code
			}
		}
	}
	if currency == "" {
		names, err := h.loadRefs(r.Context(), needAccounts)
		if err != nil {
			return "", fail(err)
		}
		use, err := h.p.GetUse.GetUse(r.Context())
		if err != nil {
			return "", fail(err)
		}
		currency = usualCurrency(names, usualCurrencies(names, use), account)
	}
	user, _ := webserver.UserFrom(r.Context())
	details := usecase.NoteDetails{
		Source: webSource, Actor: user.Name, IdempotencyKey: key.String(),
		// A form has no words of the owner, and the inbox refuses a key that comes back
		// with other words: these are the same for a form that was refused, put right and
		// sent again, which then notes what it says.
		Words:       formWords,
		OccurredOn:  day,
		Description: strings.TrimSpace(f.Get(fieldDescription)),
	}
	// The form is a change of a draft, which has to be there still and of the kind of the
	// form. What the draft has and the form does not is carried over: its area when the
	// form has no field for it, and its
	// project or that it has none.
	var old *usecase.NamedTransaction
	if raw := f.Get(fieldReplaces); raw != "" {
		names, err := h.loadRefs(r.Context(), needAccounts|needCategories)
		if err != nil {
			return "", fail(err)
		}
		found, filled, err := h.changeable(r.Context(), names, raw)
		if err != nil {
			return "", fail(err)
		}
		if found == nil || filled.Get(fieldKind) != kind {
			return "", refusal("changed")
		}
		old = found
		details.Area, details.Project, details.NoProject = old.Area, old.Project, old.Project == ""
	}
	// Only the form of an expense has a field for the area, and one that was open since
	// before it had is no answer to it.
	if kind == entryExpense && f.Has(fieldArea) {
		details.Area = f.Get(fieldArea)
	}
	lines := []usecase.NoteLine{{Category: category, Amount: amount}}
	var noted usecase.NoteOutput
	switch kind {
	case entryIncome:
		noted, err = h.p.NoteIncome.NoteIncome(r.Context(), usecase.NoteIncomeInput{NoteDetails: details, Account: account, Currency: currency, Lines: lines})
	case entryTransfer:
		noted, err = h.p.NoteTransfer.NoteTransfer(r.Context(), usecase.NoteTransferInput{NoteDetails: details, FromAccount: account, ToAccount: to, Instrument: currency, Amount: amount})
	default:
		in := usecase.NoteExpenseInput{NoteDetails: details, Account: account, Currency: currency, Lines: lines, Foreign: f.Get(fieldForeign) != ""}
		if old != nil {
			// The draft it takes the place of is not what the account spent besides it.
			in.Replaces = &old.ID
		}
		noted, err = h.p.NoteExpense.NoteExpense(r.Context(), in)
	}
	var name *usecase.UnknownNameError
	if errors.As(err, &name) && name.What == "area" && kind == entryExpense && f.Has(fieldArea) {
		if name.Ambiguous {
			return "", refusal("ambiguous")
		}
		return "", refusal("gone")
	}
	if err != nil {
		return "", noteRefused(err)
	}
	// What the rule of the account noted with it, or that it could not.
	also := ""
	for _, with := range noted.FollowOns {
		switch {
		case also == "":
			also = with.What
		case also != with.What:
			also = "both"
		}
	}
	if noted.FollowErr != nil {
		slog.ErrorContext(r.Context(), "note what the rule of the account gives with an expense", "expense", noted.Transaction.ID, "err", noted.FollowErr)
		also = "failed"
	}
	// A key that noted an expense before notes nothing now, whatever the form says this
	// time: the page must not say that it did. What it noted may be a draft no more.
	done := "noted"
	switch {
	case noted.Duplicate && noted.Transaction.Status == string(model.StatusDraft):
		done = "already"
	case noted.Duplicate:
		done = "counted"
	}
	// The form was a change of a draft: now that what it says is noted, that draft goes.
	// It is discarded after, so that a form that is refused loses nothing. Whatever comes
	// of it, the page says how many drafts there are now: none of this is one step.
	switch {
	case old == nil, old.ID == noted.Transaction.ID:
		// Nothing to discard: the form noted something new, or its key noted the very
		// draft it names.
	case done == "counted":
		done = "settled"
	default:
		// again is whether the key noted before: nothing was noted now, and no outcome
		// may say that it was.
		again := done == "already"
		// An invoice that was noted as the old draft is noted as the new one from now
		// on, before the old one goes and takes that with it. A picture is of both, until
		// the old one goes: one that could not be discarded still has it.
		h.moveInvoice(r, old.ID, noted.Transaction.ID)
		h.sharePicture(r, old.ID, noted.Transaction.ID)
		// The new draft is there already: the one who sent the form going away does not
		// leave the old one beside it.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), discardWait)
		discarded, err := h.p.DiscardNotedDraft.DiscardNotedDraft(ctx, old.ID)
		cancel()
		var notNoted *usecase.NotNotedError
		refused := errors.As(err, &notNoted) || errors.Is(err, model.ErrNotDraft) || errors.Is(err, model.ErrPartOfPlan)
		if refused {
			// The old one stays, as what the invoice was noted as: it may be confirmed,
			// and the new draft is the one the owner is told to look at.
			h.moveInvoice(r, noted.Transaction.ID, old.ID)
		}
		switch {
		case err == nil && discarded && again:
			// The draft was left when the key noted: the change is finished now, with
			// what was sent then and not with what the form says this time.
			done = "finished"
		case err == nil && discarded:
			done = "replaced"
		case err == nil && !again:
			done = "doubled"
		case err == nil:
		case refused && again:
			done = "stale"
		case refused:
			done = "kept"
		default:
			slog.ErrorContext(r.Context(), "discard the draft that a form was a change of", "draft", old.ID, "err", err)
			done = "leftover"
			if again {
				done = "pending"
			}
		}
	}
	// A change came from the page of the drafts and goes back to it, at what it noted.
	if old != nil {
		at := noted.Transaction.ID.String()
		return link(notedHref, url.Values{"done": {done}, "also": {also}, "at": {at}}) + "#d-" + at, nil
	}
	// The form asked for what it notes to be confirmed at once. Only what was noted just
	// now is: what a key noted before may not be what the form says this time. The draft
	// is there already, so the one who sent the form going away does not leave it half
	// done; one that is not confirmed stays a draft, and the page says so.
	// What the rule of the account should have noted with it and could not is noted when
	// the key comes back, as long as the expense is a draft: so that one is left a draft
	// too. And of a key that noted a draft before, the page says that the draft waits.
	switch asked := f.Get(fieldThen) == thenConfirm; {
	case !asked:
	case done == "already":
		done = "waiting"
	case done != "noted":
	case noted.FollowErr != nil:
		done, also = "held", ""
	default:
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), confirmWait)
		_, err := h.p.ConfirmNotedDrafts.ConfirmNotedDrafts(ctx, []uuid.UUID{noted.Transaction.ID})
		cancel()
		done = "recorded"
		if err != nil {
			slog.ErrorContext(r.Context(), "confirm what a form noted", "transaction", noted.Transaction.ID, "err", err)
			done = "unconfirmed"
		}
	}
	// The next form leaves the currency to the account again: one that was named for this
	// expense is not that of the next, which may be paid by another account.
	return link(expenseHref, url.Values{
		fieldKind: {kind}, fieldAccount: {account}, fieldTo: {to}, fieldCategory: {category}, "done": {done}, "also": {also},
	}), nil
}

// amountPattern is an amount as a form may write it: digits, with commas between the
// thousands or none at all, and a point before the decimals. No sign and no exponent,
// and a comma is never a decimal point: 85,5 is refused, not read as 855, and so is
// 0,500, which no one writes for five hundred.
var amountPattern = regexp.MustCompile(`^([1-9]\d{0,2}(,\d{3})+|\d+)(\.\d+)?$`)

// maxAmountLength is the longest an amount may be written, as the tools take it.
const maxAmountLength = 40

func amountOf(text string) (decimal.Decimal, bool) {
	text = strings.TrimSpace(text)
	if len(text) > maxAmountLength || !amountPattern.MatchString(text) {
		return decimal.Decimal{}, false
	}
	amount, err := decimal.NewFromString(strings.ReplaceAll(text, ",", ""))
	return amount, err == nil && amount.IsPositive()
}

// noteRefused is what the ledger refused of a form: a refusal when the one who filled
// the form can put it right, anything else is a fault.
func noteRefused(err error) error {
	var name *usecase.UnknownNameError
	var rate *usecase.RateUnavailableError
	switch {
	case errors.As(err, &name) && (name.What == "area" || name.What == "project"):
		// Only a change carries these, from its draft: the form has no field to choose
		// another in (an area that an expense was given in the form is not one).
		return refusal("place")
	case errors.As(err, &name) && name.Ambiguous:
		return refusal("ambiguous")
	case errors.As(err, &name):
		return refusal("gone")
	case errors.Is(err, model.ErrSameAccount):
		return refusal("same")
	case errors.Is(err, model.ErrTextHasNUL):
		return refusal("text")
	case errors.As(err, &rate):
		return refusal("rate")
	case errors.Is(err, model.ErrTooManyDecimals):
		return refusal("decimals")
	case errors.Is(err, model.ErrAmountNotPositive), errors.Is(err, usecase.ErrWorthTooLittle):
		return refusal("small")
	case errors.Is(err, model.ErrWordsDiffer), errors.Is(err, model.ErrDiscarded), errors.Is(err, model.ErrKindDiffers):
		return refusal("sent")
	case errors.Is(err, model.ErrArchived):
		return refusal("archived")
	}
	return fail(err)
}
