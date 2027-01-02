// Package advisor declares what the finance use cases need of a language model: an answer
// in words to a question that comes with the figures it is about. The model is outside, and
// what is sent to it leaves this machine.
package advisor

import (
	"context"
	"errors"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

// WhyNot is why a model gave no answer, as the word that is stored of it: one of the
// errors above, a wait that ran out, which is the model being busy, or anything else.
func WhyNot(err error) model.AnalysisFailure {
	switch {
	case errors.Is(err, ErrKey):
		return model.AnalysisFailedKey
	case errors.Is(err, ErrCredit):
		return model.AnalysisFailedCredit
	case errors.Is(err, ErrRefused):
		return model.AnalysisFailedRefused
	case errors.Is(err, ErrBusy), errors.Is(err, context.DeadlineExceeded):
		return model.AnalysisFailedBusy
	}
	return model.AnalysisFailedOther
}

// Why a model does not answer, as far as the use cases tell the reasons apart. Any other
// error is one they have no word for.
var (
	// ErrKey is returned when the model refuses the key it is asked with.
	ErrKey = errors.New("the model refused the key")
	// ErrCredit is returned when the account of the key has no credit left, or has spent
	// as much as it may: asking again does not help until that changes.
	ErrCredit = errors.New("the account has no credit left")
	// ErrRefused is returned when the model declines to answer.
	ErrRefused = errors.New("the model declined to answer")
	// ErrBusy is returned when the model is too busy to answer, or the account has reached
	// a limit of how much it may ask: asking later may work.
	ErrBusy = errors.New("the model is busy")
)

// Question is what a model is asked: who it is to be and how it is to answer (System), and
// the figures with the question (Prompt).
type Question struct {
	System string
	Prompt string
	// Picture is a picture to look at with the question; nil when there is none.
	Picture *Picture
	// Schema, when set, is a JSON Schema: the text of the answer is then JSON that fits
	// it, unless the answer is cut short.
	Schema []byte
	// For is what the answer is for, and Subject which analysis, scan or fetch: what it
	// costs is kept by them, and neither is sent.
	For     model.ModelPurpose
	Subject uuid.UUID
}

// Picture is a picture as a model takes it: a JPEG, PNG, WebP or GIF of a few megabytes.
type Picture struct {
	// MediaType is "image/jpeg", "image/png", "image/webp" or "image/gif".
	MediaType string
	Data      []byte
}

// Answer is what a model said, the model that said it, and what it took. Truncated tells
// that the text is not whole: it reached the most the model may write, or did not end as
// an answer ends. The text may then be empty, and is not of the form that was asked for.
type Answer struct {
	Text         string
	Truncated    bool
	Model        string
	InputTokens  int
	OutputTokens int
}

// Advisor asks a model once and returns what it said. It keeps nothing of what it is asked.
// With an error, the answer has the model and what it took when that is known.
type Advisor interface {
	Ask(ctx context.Context, q Question) (Answer, error)
}
