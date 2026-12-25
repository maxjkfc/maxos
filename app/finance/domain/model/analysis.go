package model

import (
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// MaxAnalysisQuestion is the most characters the owner's question to an analysis may have.
const MaxAnalysisQuestion = 500

var (
	// ErrAnalysisQuestionTooLong is returned for a question of more than MaxAnalysisQuestion
	// characters.
	ErrAnalysisQuestionTooLong = errors.New("the question is too long")
	// ErrAnalysisMonthToCome is returned for an analysis of a month that has not begun.
	ErrAnalysisMonthToCome = errors.New("the month has not begun")
	// ErrAnalysisLimit is returned when as many analyses were asked for today as a day may have.
	ErrAnalysisLimit = errors.New("no more analyses today")
)

// AnalysisStatus is where an analysis stands.
type AnalysisStatus string

// The statuses of an analysis. It is pending from when it is asked for until the answer
// comes, which makes it done, or does not, which makes it failed. It changes once.
const (
	AnalysisPending AnalysisStatus = "pending"
	AnalysisDone    AnalysisStatus = "done"
	AnalysisFailed  AnalysisStatus = "failed"
)

// AnalysisFailure is why an analysis failed, as a word.
type AnalysisFailure string

// Why an analysis fails.
const (
	// AnalysisFailedKey: the model refused the key it was asked with.
	AnalysisFailedKey AnalysisFailure = "key"
	// AnalysisFailedCredit: the account of the key has no credit left.
	AnalysisFailedCredit AnalysisFailure = "credit"
	// AnalysisFailedBusy: the model was too busy, or the limit of the account was reached.
	AnalysisFailedBusy AnalysisFailure = "busy"
	// AnalysisFailedEmpty: the model answered with nothing, as when it used all it may
	// write on thinking.
	AnalysisFailedEmpty AnalysisFailure = "empty"
	// AnalysisFailedRefused: the model declined to answer.
	AnalysisFailedRefused AnalysisFailure = "refused"
	// AnalysisFailedInterrupted: the answer never came, as when the program stopped while it
	// waited. Nothing stores it: it is what a pending analysis is read as once it is old.
	AnalysisFailedInterrupted AnalysisFailure = "interrupted"
	// AnalysisFailedOther: anything else, which the log has.
	AnalysisFailedOther AnalysisFailure = "other"
)

// Analysis is what the owner asked a model to say of a month's spending, and what it said.
// The answer is the words of the model: no figure of the ledger is read from it.
type Analysis struct {
	ID uuid.UUID
	// Month is the first day of the month that was asked about, at midnight UTC.
	Month time.Time
	// Question is what the owner asked besides; empty when nothing.
	Question string
	Status   AnalysisStatus
	// Answer is set once it is done, and Failure once it failed. Truncated tells that the
	// answer was cut short.
	Answer    string
	Truncated bool
	Failure   AnalysisFailure
	// Model is the model that answered, and InputTokens and OutputTokens what the answer
	// took, as the model says them; all zero until it is done.
	Model        string
	InputTokens  int
	OutputTokens int
	// Actor is who asked.
	Actor       string
	RequestedAt time.Time
	// FinishedAt is nil while it is pending.
	FinishedAt *time.Time
}

// NewAnalysis returns a pending analysis of the month that day falls in, asked at now. The
// question is trimmed, its line breaks are those of a form made single (a browser sends
// two characters for one), and it may be empty. A month after the one now is in is
// ErrAnalysisMonthToCome, no day ErrMonthRequired, and a question with a NUL character,
// which the database cannot store, ErrTextHasNUL.
func NewAnalysis(id uuid.UUID, day time.Time, question, actor string, now time.Time) (Analysis, error) {
	if day.IsZero() {
		return Analysis{}, ErrMonthRequired
	}
	month := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC)
	today := DateOf(now)
	if month.After(today) {
		return Analysis{}, ErrAnalysisMonthToCome
	}
	question = strings.TrimSpace(strings.ReplaceAll(question, "\r\n", "\n"))
	if strings.ContainsRune(question, 0) {
		return Analysis{}, ErrTextHasNUL
	}
	if utf8.RuneCountInString(question) > MaxAnalysisQuestion {
		return Analysis{}, ErrAnalysisQuestionTooLong
	}
	return Analysis{ID: id, Month: month, Question: question, Status: AnalysisPending, Actor: actor, RequestedAt: now}, nil
}

// AnalysisAnswer is what a model answered an analysis with.
type AnalysisAnswer struct {
	Text string
	// Truncated tells that the text was cut short.
	Truncated    bool
	Model        string
	InputTokens  int
	OutputTokens int
}
