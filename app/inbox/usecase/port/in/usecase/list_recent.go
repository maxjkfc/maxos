package usecase

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// DefaultRecent and MaxRecent are how many items are listed when no limit is given, and at
// most.
const (
	DefaultRecent = 10
	MaxRecent     = 50
)

// ListRecent lists the most recently captured inbox items.
type ListRecent interface {
	ListRecent(ctx context.Context, in ListRecentInput) (ListRecentOutput, error)
}

// ListRecentInput limits the listing.
type ListRecentInput struct {
	// Limit is how many items to return. Zero means DefaultRecent; other
	// values are brought into the range 1 to MaxRecent.
	Limit int
}

// ListRecentOutput holds the items, newest first.
type ListRecentOutput struct {
	Items []RecentItem
}

// RecentItem is an inbox item as listed.
type RecentItem struct {
	ID         uuid.UUID
	ReceivedAt time.Time
	// Source is the channel the item arrived through, e.g. "mcp-http".
	Source string
	// Actor is the identity that sent the item.
	Actor string
	Kind  string
	// Text is the note text when the item has one, otherwise empty.
	Text string
}
