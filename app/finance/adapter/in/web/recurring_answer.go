package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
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
	// fieldCharge is the charge that is cancelled before it is due.
	fieldCharge = "charge"
	// fieldTransaction is the expense that a charge is said to be.
	fieldTransaction = "transaction"
	// fieldSeen says that the page had what may be the charge beside the button.
	fieldSeen = "seen"
)

// What the page says was just done, and what it refused an answer for.
var (
	recurringDone = map[string]string{
		"recorded":    "記好了，也確認了。",
		"already":     "這一次已經記過了，沒有再記一筆。",
		"unconfirmed": "記成草稿了，但沒有確認成功。請到「確認草稿」頁確認。",
		"held":        "記成草稿了，但帳戶的回饋或手續費沒有記下來，所以還沒確認。請到「確認草稿」頁看一下。",
		"linked":      "連到那筆支出了，沒有再記一筆。",
		"skipped":     "好，這次沒有扣。下次到期會再問。",
		"stopped":     "取消了，之後不會再問。這裡只是不再提醒：訂閱本身要到那個服務去取消。",
	}
	recurringRefused = map[refusal]string{
		"amount":      "金額要是大於 0 的數字，例如 490 或 21.31。請用半形數字，小數點用句點。",
		"answered":    "這一次已經處理過了，或那天不用扣，所以沒有變。",
		"maybe":       "帳本裡多了一筆可能就是它的支出。請先看下面那一筆，再回答一次。",
		"not_it":      "那筆支出已經是別的固定扣款，或已經作廢，不能連。",
		"outdated":    "這個固定扣款的帳戶、類別或領域已經不能用了。請 AI 改好設定再記。",
		"unavailable": "這次沒有記下來。請稍後再試，或請 AI 記。",
	}
)

func (h *handlers) answersRecurring() bool {
	return h.p.RecordCharge != nil && h.p.SettleRecurringCharge != nil && h.p.StopRecurringCharge != nil && h.p.ConfirmNotedDrafts != nil
}

// answer is what a handler makes of a charge that is still due on the day of the path.
type answer func(r *http.Request, c usecase.RecurringCharge, day time.Time) (done string, err error)

// answered has the charge and the day of the path answered with a. A day that is not due
// any more was answered by another page or the AI, and is left as it was said then.
func (h *handlers) answered(a answer) webserver.Action {
	return func(r *http.Request) (string, error) {
		id, err := pathID(r.PathValue("charge"), "這個固定扣款")
		if err != nil {
			return "", err
		}
		all, err := h.p.GetRecurringCharges.GetRecurringCharges(r.Context())
		if err != nil {
			return "", fail(err)
		}
		day, err := time.Parse(time.DateOnly, r.PathValue("day"))
		i := slices.IndexFunc(all.Charges, func(c usecase.RecurringCharge) bool { return c.ID == id })
		if err != nil || i < 0 || !slices.ContainsFunc(all.Due, func(d usecase.DueCharge) bool { return d.ChargeID == id && d.DueOn.Equal(day) }) {
			return refusedRecurring("answered"), nil
		}
		done, err := a(r, all.Charges[i], day)
		var why refusal
		switch {
		case errors.As(err, &why):
			return refusedRecurring(why), nil
		case err != nil:
			return "", err
		}
		return link(recurringHref, url.Values{"done": {done}}), nil
	}
}

func refusedRecurring(why refusal) string {
	return link(recurringHref, url.Values{"refused": {string(why)}})
}

// wasCharged notes the charge with the amount of the form and confirms it: the owner has
// said that it was charged, and how much.
func (h *handlers) wasCharged(r *http.Request, c usecase.RecurringCharge, day time.Time) (string, error) {
	amount, ok := amountOf(r.PostForm.Get(fieldAmount))
	if !ok {
		return "", refusal("amount")
	}
	user, _ := webserver.UserFrom(r.Context())
	noted, err := h.p.RecordCharge.RecordCharge(r.Context(), usecase.RecordChargeInput{
		Source: webSource, Actor: user.Name, Name: c.Name, DueOn: day, Amount: &amount, NotRecorded: r.PostForm.Get(fieldSeen) != "",
	})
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
		return "already", nil
	case noted.FollowErr != nil:
		slog.ErrorContext(r.Context(), "note what the rule of the account gives with a recurring charge", "expense", noted.Transaction.ID, "err", noted.FollowErr)
		return "held", nil
	}
	// It is noted already: the one who answered going away does not leave it half done.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), confirmWait)
	defer cancel()
	if _, err := h.p.ConfirmNotedDrafts.ConfirmNotedDrafts(ctx, []uuid.UUID{noted.Transaction.ID}); err != nil {
		slog.ErrorContext(r.Context(), "confirm a recurring charge", "transaction", noted.Transaction.ID, "err", err)
		return "unconfirmed", nil
	}
	return "recorded", nil
}

// isExpense says that the charge is the expense of the form.
func (h *handlers) isExpense(r *http.Request, c usecase.RecurringCharge, day time.Time) (string, error) {
	id, err := uuid.Parse(r.PostForm.Get(fieldTransaction))
	if err != nil {
		return "", refusal("not_it")
	}
	return "linked", h.settle(r, c, day, &id)
}

func (h *handlers) wasNotCharged(r *http.Request, c usecase.RecurringCharge, day time.Time) (string, error) {
	return "skipped", h.settle(r, c, day, nil)
}

// isCancelled stops the charge and says that it was not charged on the day. It is stopped
// first: were only that done, the day would still be there to be answered.
func (h *handlers) isCancelled(r *http.Request, c usecase.RecurringCharge, day time.Time) (string, error) {
	if _, err := h.p.StopRecurringCharge.StopRecurringCharge(r.Context(), c.ID); err != nil {
		return "", fail(err)
	}
	return "stopped", h.settle(r, c, day, nil)
}

func (h *handlers) settle(r *http.Request, c usecase.RecurringCharge, day time.Time, transaction *uuid.UUID) error {
	_, err := h.p.SettleRecurringCharge.SettleRecurringCharge(r.Context(), usecase.SettleRecurringChargeInput{ChargeID: c.ID, DueOn: day, TransactionID: transaction})
	switch {
	case errors.Is(err, usecase.ErrChargeNotDue):
		return refusal("answered")
	case errors.Is(err, usecase.ErrNotTheExpense), transaction != nil && errors.Is(err, model.ErrNotFound):
		return refusal("not_it")
	}
	return fail(err)
}

// cancelCharge stops the charge that the form chose, before it is due again. What is due
// by now stays to be answered.
func (h *handlers) cancelCharge(r *http.Request) (string, error) {
	id, err := pathID(r.PostForm.Get(fieldCharge), "這個固定扣款")
	if err != nil {
		return "", err
	}
	if _, err := h.p.StopRecurringCharge.StopRecurringCharge(r.Context(), id); err != nil {
		return "", fail(err)
	}
	return link(recurringHref, url.Values{"done": {"stopped"}}), nil
}
