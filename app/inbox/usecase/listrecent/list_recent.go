// Package listrecent implements the ListRecent use case: it lists the most
// recently captured inbox items.
package listrecent

import (
	"context"
	"fmt"

	"github.com/maxjkfc/maxos/app/inbox/usecase/port/in/usecase"
	"github.com/maxjkfc/maxos/app/inbox/usecase/port/out/repo"
)

// Service implements usecase.ListRecent.
type Service struct {
	repo repo.InboxRepo
}

var _ usecase.ListRecent = (*Service)(nil)

// ListRecent returns the newest items first. An unset limit means the default;
// any other limit is brought into the range 1 to the maximum.
func (s *Service) ListRecent(ctx context.Context, in usecase.ListRecentInput) (usecase.ListRecentOutput, error) {
	limit := in.Limit
	if limit == 0 {
		limit = usecase.DefaultRecent
	}
	limit = min(max(limit, 1), usecase.MaxRecent)

	items, err := s.repo.ListRecent(ctx, limit)
	if err != nil {
		return usecase.ListRecentOutput{}, fmt.Errorf("list recent inbox items: %w", err)
	}
	out := usecase.ListRecentOutput{Items: make([]usecase.RecentItem, 0, len(items))}
	for _, item := range items {
		out.Items = append(out.Items, usecase.RecentItem{
			ID:         item.ID,
			ReceivedAt: item.ReceivedAt,
			Source:     item.Source,
			Actor:      item.Actor,
			Kind:       string(item.Kind),
			Text:       item.Text(),
		})
	}
	return out, nil
}
