package model_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/maxjkfc/maxos/app/finance/domain/model"
)

func TestAnAnalysisIsOfAMonthThatHasBegun(t *testing.T) {
	taipei := time.FixedZone("UTC+8", 8*60*60)
	// The 1st of December in Taipei, while it is still November in UTC.
	now := time.Date(2026, 12, 1, 0, 30, 0, 0, taipei)
	id := uuid.New()

	a, err := model.NewAnalysis(id, time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC), "  為什麼？\n", "me", now)
	if err != nil {
		t.Fatalf("the month today is in: %v", err)
	}
	if a.ID != id || !a.Month.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) || a.Question != "為什麼？" || a.Status != model.AnalysisPending || a.Actor != "me" || !a.RequestedAt.Equal(now) || a.FinishedAt != nil {
		t.Errorf("the analysis is %+v", a)
	}
	for name, tt := range map[string]struct {
		day      time.Time
		question string
		want     error
	}{
		"no month":        {time.Time{}, "", model.ErrMonthRequired},
		"the month after": {time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), "", model.ErrAnalysisMonthToCome},
		"a long question": {now, strings.Repeat("問", model.MaxAnalysisQuestion+1), model.ErrAnalysisQuestionTooLong},
		"a NUL":           {now, "為什麼\x00", model.ErrTextHasNUL},
	} {
		if _, err := model.NewAnalysis(id, tt.day, tt.question, "me", now); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", name, err, tt.want)
		}
	}
	// A line break is one character, though a form sends two for it: a question that a
	// browser lets through at the most it may be is taken.
	lines := strings.Repeat("問", model.MaxAnalysisQuestion-4) + "\r\n問\r\n"
	if a, err := model.NewAnalysis(id, now, lines+"問", "me", now); err != nil || strings.Contains(a.Question, "\r") {
		t.Errorf("a question of the most characters with line breaks: %q, %v", a.Question, err)
	}
	// Spaces around the question do not count toward its length.
	if _, err := model.NewAnalysis(id, now, " "+strings.Repeat("問", model.MaxAnalysisQuestion)+" ", "me", now); err != nil {
		t.Errorf("a question of the most characters with spaces around it: %v", err)
	}
}
