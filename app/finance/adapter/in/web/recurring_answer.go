package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
	"github.com/maxjkfc/maxos/app/finance/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/pkg/webserver"
)

// What the owner answers of a recurring charge that is due: that it was charged, which
// notes it and confirms it at once, that it is an expense that is there already, that it
// was not charged this time, or that it is cancelled and charged no more. They are there
// only on pages that take forms.

const (
	// fieldCharge and fieldDay are the charge and the day that an answer is about.
	fieldCharge = "charge"
	fieldDay    = "day"
	// fieldTransaction is the expense that a charge is said to be.
	fieldTransaction = "transaction"
	// fieldSeen is an expense that the page said may be the charge, one field for each.
	fieldSeen = "seen"
	// fieldTerms is the account and the currency that the page said it is charged in.
	fieldTerms = "terms"
)

// recordWait is how long a charge is given to be noted, which may ask for a rate.
const recordWait = 30 * time.Second

// What the page says was just done, and what it refused an answer for.
var (
	recurringDone = map[string]string{
		"recorded":      "記好了，也確認了。",
		"already":       "這一次已經記過了，沒有再記一筆。",
		"waiting":       "這一次已經記成草稿，還沒確認，金額可能和剛才填的不同。請到「確認草稿」頁看過再確認。",
		"unconfirmed":   "記成草稿了，但沒有確認成功。請到「確認草稿」頁確認。",
		"held":          "記成草稿了，還沒確認：照這個帳戶的規則該多記的回饋或手續費沒有記成。直接確認不會補上，缺的請 AI 補記。",
		"linked":        "連到那筆支出了，沒有再記一筆。",
		"linked_still":  "連到那筆支出了。但剛才另外記的那一筆還在帳本裡：重複的話請 AI 作廢。",
		"skipped":       "好，這次沒有扣。下次到期會再問。",
		"skipped_still": "好，這次沒有扣。但剛才記的那一筆還在帳本裡：不要的話請 AI 作廢。",
		"stopped":       "取消了，之後不會再到期。這裡只是不再提醒：訂閱本身要到那個服務去取消。",
		"stopped_still": "取消了，之後不會再到期。但剛才記的那一筆還在帳本裡：不要的話請 AI 作廢。",
		"stopped_due":   "取消了，之後不會再到期。已經到期的還在下面，要回答有沒有扣。",
	}
	recurringRefused = map[refusal]string{
		"amount":      "金額要是大於 0 的數字，例如 490 或 21.31，小數位數不能比這個幣別多。請用半形數字，小數點用句點。",
		"answered":    "這一次已經處理過了，或那天不用扣，所以沒有變。",
		"maybe":       "帳本裡多了可能就是它的支出，所以還沒有記。請先看這裡列出的，再回答一次。",
		"terms":       "這個固定扣款的帳戶或幣別剛才改過，所以還沒有記。請看過現在的設定與金額再回答一次。",
		"not_it":      "那筆支出已經是別的固定扣款，或已經作廢，不能連。",
		"outdated":    "這個固定扣款的帳戶、類別或領域已經不能用了。請 AI 改好設定再記。",
		"unavailable": "這次沒有記下來，可能是查不到匯率。請稍後再試，或請 AI 記。",
	}
)

func (h *handlers) answersRecurring() bool {
	return h.p.RecordCharge != nil && h.p.SettleRecurringCharge != nil && h.p.StopRecurringCharge != nil && h.p.ConfirmNotedDrafts != nil
}

// chargeKey is the charge and the day of a card, as its anchor says them.
func chargeKey(charge, day string) string { return "due-" + charge + "-" + day }

// chargeTerms is what the form of a charge says it is charged in.
func chargeTerms(c usecase.RecurringCharge) string {
	return c.AccountID.String() + "|" + c.InstrumentID.String()
}

// answer is what a handler makes of a charge on a day that it is due.
type answer func(r *http.Request, c usecase.RecurringCharge, due usecase.DueCharge) (done string, err error)

// answered has the charge and the day of the path answered with a. The answers are taken
// one at a time: a form that is sent twice, or by two pages, finds the day answered by the
// first, and leaves it as it was said then: late, when there is one, is what is made of
// the form then.
func (h *handlers) answered(a answer, late func(r *http.Request, charge uuid.UUID) (done string, err error)) webserver.Action {
	return func(r *http.Request) (string, error) {
		id, err := pathID(r.PathValue("charge"), "這個固定扣款")
		if err != nil {
			return "", err
		}
		h.answering.Lock()
		defer h.answering.Unlock()
		all, err := h.p.GetRecurringCharges.GetRecurringCharges(r.Context())
		if err != nil {
			return "", fail(err)
		}
		day, err := time.Parse(time.DateOnly, r.PathValue("day"))
		i := slices.IndexFunc(all.Charges, func(c usecase.RecurringCharge) bool { return c.ID == id })
		if err != nil || i < 0 {
			return h.refusedCharge(r, "answered"), nil
		}
		j := slices.IndexFunc(all.Due, func(d usecase.DueCharge) bool { return d.ChargeID == id && d.DueOn.Equal(day) })
		if j < 0 && late != nil {
			done, err := late(r, id)
			if err != nil {
				return "", err
			}
			return link(recurringHref, url.Values{"done": {done}}), nil
		}
		if j < 0 {
			return h.answeredBefore(r, all.Recorded, id, day)
		}
		done, err := a(r, all.Charges[i], all.Due[j])
		var why refusal
		switch {
		case errors.As(err, &why):
			return h.refusedCharge(r, why), nil
		case err != nil:
			return "", err
		}
		return link(recurringHref, url.Values{"done": {done}}), nil
	}
}

// answeredBefore says what became of a day that is due no more: an expense that counts, one
// that is a draft still, which the page must not take for one that counts, or none.
func (h *handlers) answeredBefore(r *http.Request, recorded []usecase.RecordedCharge, id uuid.UUID, day time.Time) (string, error) {
	i := slices.IndexFunc(recorded, func(c usecase.RecordedCharge) bool { return c.ChargeID == id && c.DueOn.Equal(day) })
	if i < 0 || recorded[i].TransactionID == nil {
		return h.refusedCharge(r, "answered"), nil
	}
	t, err := h.p.GetTransaction.GetTransaction(r.Context(), *recorded[i].TransactionID)
	if err != nil {
		return "", fail(err)
	}
	return link(recurringHref, url.Values{"done": {recordedBefore(t.Status)}}), nil
}

func recordedBefore(status string) string {
	if status == string(model.StatusDraft) {
		return "waiting"
	}
	return "already"
}

// refusedCharge is the page again, at the charge, with the amount that was filled in: one
// that was put right is not to be confirmed as it was before. The amount of other terms is
// not that of these.
func (h *handlers) refusedCharge(r *http.Request, why refusal) string {
	charge, day := r.PathValue("charge"), r.PathValue("day")
	back := url.Values{"refused": {string(why)}, fieldCharge: {charge}, fieldDay: {day}}
	if amount := r.PostForm.Get(fieldAmount); why != "terms" && len(amount) <= maxAmountLength {
		back.Set(fieldAmount, amount)
	}
	if r.PostForm.Get(fieldForeign) != "" {
		back.Set(fieldForeign, "1")
	}
	return link(recurringHref, back) + "#" + url.PathEscape(chargeKey(charge, day))
}

// wasCharged notes the charge with the amount of the form and confirms it: the owner has
// said that it was charged, and how much.
func (h *handlers) wasCharged(r *http.Request, c usecase.RecurringCharge, due usecase.DueCharge) (string, error) {
	f := r.PostForm
	amount, ok := amountOf(f.Get(fieldAmount))
	if !ok {
		return "", refusal("amount")
	}
	if f.Get(fieldTerms) != chargeTerms(c) {
		return "", refusal("terms")
	}
	var seen []uuid.UUID
	for _, raw := range f[fieldSeen] {
		if id, err := uuid.Parse(raw); err == nil {
			seen = append(seen, id)
		}
	}
	user, _ := webserver.UserFrom(r.Context())
	// The one who answered going away does not leave it half done: a draft that is not
	// the charge's, or one that nobody was told of.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), recordWait)
	noted, err := h.p.RecordCharge.RecordCharge(ctx, usecase.RecordChargeInput{
		Source: webSource, Actor: user.Name, Name: c.Name, DueOn: due.DueOn, Amount: &amount, Seen: seen, Foreign: f.Get(fieldForeign) != "",
	})
	cancel()
	var why refusal
	switch {
	case err == nil:
	case errors.Is(err, usecase.ErrChargeMaybeRecorded):
		return "", refusal("maybe")
	case errors.Is(err, usecase.ErrChargeNotDue), errors.Is(err, usecase.ErrChargeSettled):
		return "", refusal("answered")
	case errors.Is(err, usecase.ErrChargeOutdated), errors.Is(err, model.ErrArchived):
		return "", refusal("outdated")
	case errors.Is(err, model.ErrTooManyDecimals), errors.Is(err, model.ErrAmountNotPositive), errors.Is(err, usecase.ErrWorthTooLittle):
		return "", refusal("amount")
	case errors.As(noteRefused(err), &why):
		return "", refusal("unavailable")
	default:
		return "", fail(err)
	}
	switch {
	case noted.Duplicate:
		return recordedBefore(noted.Transaction.Status), nil
	case noted.FollowErr != nil:
		slog.ErrorContext(r.Context(), "note what the rule of the account gives with a recurring charge", "expense", noted.Transaction.ID, "err", noted.FollowErr)
		return "held", nil
	}
	ctx, cancel = context.WithTimeout(context.WithoutCancel(r.Context()), confirmWait)
	defer cancel()
	if _, err := h.p.ConfirmNotedDrafts.ConfirmNotedDrafts(ctx, []uuid.UUID{noted.Transaction.ID}); err != nil {
		slog.ErrorContext(r.Context(), "confirm a recurring charge", "transaction", noted.Transaction.ID, "err", err)
		return "unconfirmed", nil
	}
	return "recorded", nil
}

// isExpense says that the charge is the expense of the form.
func (h *handlers) isExpense(r *http.Request, _ usecase.RecurringCharge, due usecase.DueCharge) (string, error) {
	id, err := uuid.Parse(r.PostForm.Get(fieldTransaction))
	if err != nil {
		return "", refusal("not_it")
	}
	return h.settle(r, due, &id, "linked")
}

func (h *handlers) wasNotCharged(r *http.Request, _ usecase.RecurringCharge, due usecase.DueCharge) (string, error) {
	return h.settle(r, due, nil, "skipped")
}

// isCancelled stops the charge and says that it was not charged on the day. It is stopped
// first: were only that done, the day would still be there to be answered again.
func (h *handlers) isCancelled(r *http.Request, c usecase.RecurringCharge, due usecase.DueCharge) (string, error) {
	said, err := h.stop(r, c.ID)
	if err != nil {
		return "", err
	}
	done, err := h.settle(r, due, nil, "stopped")
	if err != nil || done != "stopped" || said == "stopped" {
		return done, err
	}
	return h.stopped(r, c.ID)
}

// settle says what became of the day, and what the page says then: done, or that an
// expense that was noted for the day in the meantime, by the AI, is in the ledger still.
func (h *handlers) settle(r *http.Request, due usecase.DueCharge, transaction *uuid.UUID, done string) (string, error) {
	before, err := h.p.SettleRecurringCharge.SettleRecurringCharge(r.Context(), usecase.SettleRecurringChargeInput{ChargeID: due.ChargeID, DueOn: due.DueOn, TransactionID: transaction})
	switch {
	case err == nil && before != nil:
		return done + "_still", nil
	case errors.Is(err, usecase.ErrChargeNotDue):
		return "", refusal("answered")
	case errors.Is(err, usecase.ErrNotTheExpense), transaction != nil && errors.Is(err, model.ErrNotFound):
		return "", refusal("not_it")
	}
	return done, fail(err)
}

// stop stops the charge, and leaves what its days are said to be.
func (h *handlers) stop(r *http.Request, id uuid.UUID) (string, error) {
	if _, err := h.p.StopRecurringCharge.StopRecurringCharge(r.Context(), id); err != nil {
		return "", fail(err)
	}
	return h.stopped(r, id)
}

// stopped is what the page says of a charge that was stopped: whether days of it that
// were due before are there to be answered still.
func (h *handlers) stopped(r *http.Request, id uuid.UUID) (string, error) {
	all, err := h.p.GetRecurringCharges.GetRecurringCharges(r.Context())
	if err != nil {
		return "", fail(err)
	}
	if slices.ContainsFunc(all.Due, func(d usecase.DueCharge) bool { return d.ChargeID == id }) {
		return "stopped_due", nil
	}
	return "stopped", nil
}

// cancelCharge stops the charge that the form chose, before it is due again. What is due
// by now stays to be answered.
func (h *handlers) cancelCharge(r *http.Request) (string, error) {
	id, err := pathID(r.PostForm.Get(fieldCharge), "這個固定扣款")
	if err != nil {
		return "", err
	}
	h.answering.Lock()
	defer h.answering.Unlock()
	done, err := h.stop(r, id)
	if err != nil {
		return "", err
	}
	return link(recurringHref, url.Values{"done": {done}}), nil
}

// fillAnswers puts into the cards of what is due what their forms need besides: whether
// the account has a fee for a purchase abroad, and, in the card that an answer was refused
// of, why and what was filled in. It reports whether there is such a card.
func (h *handlers) fillAnswers(ctx context.Context, v *recurringView, in usecase.GetRecurringChargesOutput, q url.Values) (bool, error) {
	fees := map[uuid.UUID]bool{}
	if len(in.Due) > 0 && h.p.GetAccountRules != nil {
		rules, err := h.p.GetAccountRules.GetAccountRules(ctx)
		if err != nil {
			return false, err
		}
		for _, rule := range rules {
			fees[rule.AccountID] = rule.FeePct != nil && !rule.FeeOff
		}
	}
	key, found := chargeKey(q.Get(fieldCharge), q.Get(fieldDay)), false
	for i := range v.Due {
		row := &v.Due[i]
		account, _, _ := strings.Cut(row.Terms, "|")
		if id, err := uuid.Parse(account); err == nil {
			row.AsksForeign = fees[id]
		}
		if row.Key != key || v.Refused == "" {
			continue
		}
		found = true
		row.Refused, row.Foreign = v.Refused, q.Get(fieldForeign) != ""
		if amount := q.Get(fieldAmount); amount != "" && len(amount) <= maxAmountLength {
			row.Fill = amount
		}
	}
	return found, nil
}
