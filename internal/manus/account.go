package manus

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
)

type Account struct {
	UserID    string `json:"user_id"`
	Name      string `json:"name,omitempty"`
	Email     string `json:"email,omitempty"`
	AvatarURL string `json:"avatar_url,omitempty"`
}

func (c *Client) Account(ctx context.Context) (Account, error) {
	var user Account
	err := c.get(ctx, "user.me", nil, &user)
	if err == nil && user.UserID == "" {
		err = errors.New("missing user_id in Manus user.me response")
	}
	return user, err
}

// Total is authoritative, including for shared wallets. The individual grants
// and the plan's monthly allowance do not necessarily add up to this balance.
type Credits struct {
	Total            *int64 `json:"total_credits"`
	Free             *int64 `json:"free_credits,omitempty"`
	Periodic         *int64 `json:"periodic_credits,omitempty"`
	Addon            *int64 `json:"addon_credits,omitempty"`
	ProMonthly       *int64 `json:"pro_monthly_credits,omitempty"`
	Event            *int64 `json:"event_credits,omitempty"`
	Refresh          *int64 `json:"refresh_credits,omitempty"`
	MaxRefresh       *int64 `json:"max_refresh_credits,omitempty"`
	NextRefreshTime  string `json:"next_refresh_time,omitempty"`
	RefreshInterval  string `json:"refresh_interval,omitempty"`
	CurrentPeriodEnd string `json:"current_period_end,omitempty"`
}

func (c *Client) AvailableCredits(ctx context.Context) (Credits, error) {
	var credits Credits
	err := c.get(ctx, "usage.availableCredits", nil, &credits)
	if err == nil && credits.Total == nil {
		err = errors.New("missing total_credits in Manus usage.availableCredits response")
	}
	return credits, err
}

type UsageRecord struct {
	TaskID        string      `json:"task_id,omitempty"`
	Title         string      `json:"title,omitempty"`
	Credits       int64       `json:"credits"`
	CreatedAt     json.Number `json:"created_at"`
	Type          string      `json:"type"`
	Collaborators []struct {
		UserID   string `json:"user_id"`
		UserName string `json:"user_name"`
		Credits  int64  `json:"credits"`
	} `json:"collaborate_infos,omitempty"`
}

type UsagePage struct {
	Data       []UsageRecord `json:"data"`
	HasMore    bool          `json:"has_more"`
	NextCursor string        `json:"next_cursor,omitempty"`
}

func (c *Client) UsageHistory(ctx context.Context, limit int, cursor string) (UsagePage, error) {
	page := UsagePage{Data: []UsageRecord{}}
	if limit < 1 || limit > 100 {
		return page, errors.New("--limit must be between 1 and 100")
	}
	query := url.Values{"limit": {strconv.Itoa(limit)}}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	err := c.get(ctx, "usage.list", query, &page)
	if err == nil && page.HasMore && (page.NextCursor == "" || page.NextCursor == cursor) {
		err = errors.New("invalid pagination cursor in Manus usage.list response")
	}
	return page, err
}
