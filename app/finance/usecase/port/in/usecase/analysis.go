package usecase

import (
	"context"
	"time"

	"github.com/google/uuid"
)

const (
	// MaxAnalysesADay is how many analyses may be asked for in a day, whatever became of
	// them: each costs what the model charges for it.
	MaxAnalysesADay = 10
	// ListedAnalyses is how many of the latest analyses ListAnalyses returns.
	ListedAnalyses = 30
)

// RequestAnalysis asks a model to say how a month's spending went, and returns at once:
// the answer comes later, and GetAnalysis has it when it does. What the model is sent are
// the figures of the month that the reports have (what was earned and spent, by category,
// beside the months before, and the largest expenses with their descriptions), and the
// owner's question. They leave this machine.
//
// While an analysis is pending no other is begun: the one that is pending is returned
// (Already). A month that has not begun is model.ErrAnalysisMonthToCome, no month
// model.ErrMonthRequired, a question of more than model.MaxAnalysisQuestion characters
// model.ErrAnalysisQuestionTooLong, one with a NUL character model.ErrTextHasNUL, and one
// more than MaxAnalysesADay in a day model.ErrAnalysisLimit.
type RequestAnalysis interface {
	RequestAnalysis(ctx context.Context, in RequestAnalysisInput) (RequestAnalysisOutput, error)
}

// RequestAnalysisInput is what to ask about.
type RequestAnalysisInput struct {
	// Month is any day of the month.
	Month time.Time
	// Question is what the owner wants to know besides; it may be empty.
	Question string
	// Actor is who asks.
	Actor string
}

// RequestAnalysisOutput is the analysis that is now pending.
type RequestAnalysisOutput struct {
	ID uuid.UUID
	// Already tells that it was pending before, and nothing new was asked.
	Already bool
}

// GetAnalysis returns one analysis, or model.ErrNotFound.
type GetAnalysis interface {
	GetAnalysis(ctx context.Context, id uuid.UUID) (Analysis, error)
}

// ListAnalyses returns the latest analyses, the last asked first, ListedAnalyses at most,
// and how many may still be asked for today.
type ListAnalyses interface {
	ListAnalyses(ctx context.Context) (ListAnalysesOutput, error)
}

// ListAnalysesOutput holds the analyses.
type ListAnalysesOutput struct {
	Analyses []Analysis
	// Left is how many more may be asked for today.
	Left int
}

// Analysis is what was asked of a model about a month's spending, and what it said. The
// answer is the words of the model: its figures may be wrong, and the reports are what counts.
type Analysis struct {
	ID uuid.UUID
	// Month is the first day of the month, at midnight UTC.
	Month    time.Time
	Question string
	// Status is "pending", "done" or "failed". One that was pending for longer than an
	// answer may take is failed, as "interrupted": the program stopped while it waited.
	Status string
	// Answer is set when it is done. It has paragraphs, lines that begin with "## " as
	// headings and lines that begin with "- " as the items of a list, if the model did as
	// it was told.
	Answer string
	// Truncated tells that the answer was cut short: it reached the most a model may write.
	Truncated bool
	// Failure is set when it failed: "key" (the key was refused), "credit" (the account has
	// no credit left or has spent what it may), "busy" (the model was busy or a rate limit
	// was reached: later may work), "empty" (it answered with nothing), "refused" (it
	// declined to answer), "interrupted" or "other".
	Failure string
	// Model is the model that answered, and InputTokens and OutputTokens what it took.
	Model        string
	InputTokens  int
	OutputTokens int
	RequestedAt  time.Time
	FinishedAt   *time.Time
}
