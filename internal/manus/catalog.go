package manus

import (
	"context"
	"errors"
	"net/url"
	"strconv"
)

type TaskSummary struct {
	ID             string    `json:"id"`
	Title          string    `json:"title"`
	Profile        string    `json:"agent_profile"`
	ProjectID      string    `json:"project_id"`
	Status         string    `json:"status"`
	UpdatedAt      timestamp `json:"updated_at"`
	LastActivityAt timestamp `json:"last_activity_at"`
}

type TaskPage struct {
	Tasks      []TaskSummary `json:"data"`
	HasMore    bool          `json:"has_more"`
	NextCursor string        `json:"next_cursor"`
}

// last_activity includes UI-created and shared tasks; the default only lists
// tasks created by this API caller. Archived tasks require a separate query.
func (c *Client) Tasks(ctx context.Context, cursor string, archived bool) (TaskPage, error) {
	q := url.Values{"sort": {"last_activity"}, "limit": {"100"}, "is_archived": {strconv.FormatBool(archived)}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	var page TaskPage
	err := c.get(ctx, "task.list", q, &page)
	if err == nil && page.HasMore && page.NextCursor == "" {
		err = errors.New("Manus task.list omitted next_cursor")
	}
	return page, err
}
