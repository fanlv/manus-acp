package manus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
)

type Attachment struct {
	ContentType string `json:"content_type"`
	Filename    string `json:"filename"`
	URL         string `json:"url"`
	Path        string `json:"path"`
}

type EventMessage struct {
	Content     string       `json:"content"`
	Attachments []Attachment `json:"attachments"`
}

type AssistantMessage struct {
	EventMessage
	DeliveryKind string `json:"delivery_kind"`
	Question     struct {
		Options []string `json:"options"`
		Mode    string   `json:"selection_mode"`
	} `json:"question_expectation"`
}

type Waiting struct {
	Type        string `json:"waiting_for_event_type"`
	ID          string `json:"waiting_for_event_id"`
	Description string `json:"waiting_description"`
}

type Tool struct {
	Tool        string          `json:"tool"`
	ActionID    string          `json:"action_id"`
	Status      string          `json:"status"`
	Brief       string          `json:"brief"`
	Description string          `json:"description"`
	Params      json.RawMessage `json:"params"`
	Message     struct {
		Action string `json:"action"`
	} `json:"message"`
}

type Extraction struct {
	Success bool            `json:"success"`
	Value   json.RawMessage `json:"value"`
	Error   string          `json:"error"`
}

type Event struct {
	Extraction *Extraction      `json:"structured_output_result"`
	ID         string           `json:"id"`
	Type       string           `json:"type"`
	Timestamp  timestamp        `json:"timestamp"` // Unix milliseconds
	User       EventMessage     `json:"user_message"`
	Assistant  AssistantMessage `json:"assistant_message"`
	Error      struct {
		Type    string `json:"error_type"`
		Content string `json:"content"`
	} `json:"error_message"`
	Status struct {
		State  string  `json:"agent_status"`
		Detail Waiting `json:"status_detail"`
	} `json:"status_update"`
	Tool Tool `json:"tool_used"`
	Plan struct {
		Steps []struct {
			Title  string `json:"title"`
			Status string `json:"status"`
		} `json:"steps"`
	} `json:"plan_update"`
}

type page struct {
	Messages []Event `json:"messages"`
	HasMore  bool    `json:"has_more"`
	Next     string  `json:"next_cursor"`
}

// Events visits only events after the saved ID.
func (c *Client) Events(ctx context.Context, task, after string, visit func(Event) error) error {
	return c.EventsFrom(ctx, task, after, func(e Event) error {
		if e.ID == after {
			return nil
		}
		return visit(e)
	})
}

// EventsFrom includes the saved event when Manus returns it. A page cursor
// cannot be combined with start_event_id.
func (c *Client) EventsFrom(ctx context.Context, task, start string, visit func(Event) error) error {
	q := url.Values{"task_id": {task}, "order": {"asc"}, "limit": {"100"}, "verbose": {"true"}}
	if start != "" {
		q.Set("start_event_id", start)
	}
	seen := make(map[string]bool)
	delivered := make(map[string]bool)
	for {
		var p page
		if err := c.get(ctx, "task.listMessages", q, &p); err != nil {
			return err
		}
		for _, e := range p.Messages {
			if err := ctx.Err(); err != nil {
				return err
			}
			if e.ID == "" {
				return errors.New("missing id in Manus event")
			}
			if delivered[e.ID] {
				continue
			}
			if err := visit(e); err != nil {
				return err
			}
			delivered[e.ID] = true
		}
		if !p.HasMore {
			return nil
		}
		if p.Next == "" || seen[p.Next] {
			return errors.New("task.listMessages returned an invalid pagination cursor")
		}
		seen[p.Next] = true
		q.Del("start_event_id")
		q.Set("cursor", p.Next)
	}
}

// Target loads the exact event referenced by a confirmation or saved cursor.
func (c *Client) Target(ctx context.Context, task, event string) (Event, error) {
	q := url.Values{"task_id": {task}, "start_event_id": {event}, "limit": {"1"}, "verbose": {"true"}, "order": {"asc"}}
	var p page
	if err := c.get(ctx, "task.listMessages", q, &p); err != nil {
		return Event{}, err
	}
	if len(p.Messages) != 1 || p.Messages[0].ID != event {
		return Event{}, fmt.Errorf("missing Manus event %s", event)
	}
	return p.Messages[0], nil
}

func (c *Client) Command(ctx context.Context, task, event string) (command, cwd string, err error) {
	target, err := c.Target(ctx, task, event)
	if err != nil {
		return "", "", err
	}
	if target.Type != "tool_used" || target.Tool.Tool != "terminal" {
		return "", "", fmt.Errorf("expected a terminal event for %s", event)
	}
	var params struct {
		Command string `json:"command"`
		Cwd     string `json:"cwd"`
	}
	if err := json.Unmarshal(target.Tool.Params, &params); err != nil || params.Command == "" {
		return "", "", errors.New("missing terminal command")
	}
	return params.Command, params.Cwd, nil
}
