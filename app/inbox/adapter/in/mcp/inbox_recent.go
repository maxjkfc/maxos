package mcp

import (
	"context"
	"fmt"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/maxjkfc/maxos/app/inbox/usecase/port/in/usecase"
)

type recentInput struct {
	Limit int `json:"limit,omitempty" jsonschema:"How many items to return, 1 to 50. Defaults to 10."`
}

type recentItem struct {
	ID         string `json:"id" jsonschema:"Unique id of the inbox item."`
	ReceivedAt string `json:"received_at" jsonschema:"When the item was stored, RFC 3339."`
	Source     string `json:"source" jsonschema:"Channel the item arrived through, for example mcp-http."`
	Actor      string `json:"actor" jsonschema:"Identity that captured the item."`
	Kind       string `json:"kind" jsonschema:"Item type, for example note."`
	Text       string `json:"text" jsonschema:"The note text when the item has one, otherwise empty."`
}

type recentOutput struct {
	Items []recentItem `json:"items" jsonschema:"Inbox items, newest first."`
}

func addInboxRecentTool(s *sdk.Server, recent usecase.ListRecent) {
	closed := false
	sdk.AddTool(s, &sdk.Tool{
		Name: "inbox_recent",
		Description: "List the most recent maxos inbox items, newest first. " +
			"Use it to check what has already been captured, for example before re-capturing something the owner may have saved earlier.",
		Annotations: &sdk.ToolAnnotations{
			Title:         "Recent inbox items",
			ReadOnlyHint:  true,
			OpenWorldHint: &closed,
		},
	}, func(ctx context.Context, _ *sdk.CallToolRequest, in recentInput) (*sdk.CallToolResult, recentOutput, error) {
		out, err := recent.ListRecent(ctx, usecase.ListRecentInput{Limit: in.Limit})
		if err != nil {
			return nil, recentOutput{}, fmt.Errorf("could not read the inbox: %w", err)
		}
		items := make([]recentItem, 0, len(out.Items))
		for _, item := range out.Items {
			items = append(items, recentItem{
				ID:         item.ID.String(),
				ReceivedAt: formatTime(item.ReceivedAt),
				Source:     item.Source,
				Actor:      item.Actor,
				Kind:       item.Kind,
				Text:       item.Text,
			})
		}
		return nil, recentOutput{Items: items}, nil
	})
}
