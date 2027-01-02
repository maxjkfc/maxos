package model

import (
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

// ModelPurpose is what a model is asked for, as a word.
type ModelPurpose string

// What a model is asked for.
const (
	// ModelForAnalysis: how the spending of a month went.
	ModelForAnalysis ModelPurpose = "analysis"
	// ModelForScan: the expenses on a picture.
	ModelForScan ModelPurpose = "scan"
	// ModelForInvoices: the categories of the invoices of a fetch.
	ModelForInvoices ModelPurpose = "invoices"
)

// ModelCall is one time a model was asked and answered, whether the answer was of use or not.
type ModelCall struct {
	ID      uuid.UUID
	Purpose ModelPurpose
	// SubjectID is the analysis, the scan or the fetch of invoices it was asked for.
	SubjectID    uuid.UUID
	Model        string
	InputTokens  int
	OutputTokens int
	// Cost is what it took in USD by the list price of then; nil when the price of the
	// model is not known.
	Cost    *decimal.Decimal
	AskedAt time.Time
}
