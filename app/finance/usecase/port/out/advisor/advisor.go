// Package advisor declares what the finance use cases need of a language model: an answer
// in words to a question that comes with the figures it is about. The model is outside, and
// what is sent to it leaves this machine.
package advisor

import (
	"context"
	"errors"
)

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
}

// Answer is what a model said, the model that said it, and what it took. Truncated tells
// that the text was cut short, because it reached the most the model may write; the text
// may then be empty.
type Answer struct {
	Text         string
	Truncated    bool
	Model        string
	InputTokens  int
	OutputTokens int
}

// Advisor asks a model once and returns what it said. It keeps nothing of what it is asked.
type Advisor interface {
	Ask(ctx context.Context, q Question) (Answer, error)
}
