package manus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
)

// A message can mix plain text and explicitly supplied attachments.
type Part struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	FileID   string `json:"file_id,omitempty"`
	FileURL  string `json:"file_url,omitempty"`
	FileData string `json:"file_data,omitempty"`
	Filename string `json:"filename,omitempty"`
	MIMEType string `json:"mime_type,omitempty"`
}
type Message struct {
	Content []Part `json:"content"`
}
type Environment struct {
	DeviceID  string `json:"device_id"`
	Directory string `json:"working_directory,omitempty"`
	Worktree  bool   `json:"worktree,omitempty"`
}
type CreateRequest struct {
	Message     Message         `json:"message"`
	Profile     string          `json:"agent_profile"`
	ProjectID   string          `json:"project_id,omitempty"`
	Interactive bool            `json:"interactive_mode"`
	Schema      json.RawMessage `json:"structured_output_schema,omitempty"`
	AsyncTitle  bool            `json:"async_title"`
	Environment *Environment    `json:"execution_environment,omitempty"`
}

func (c *Client) Create(ctx context.Context, req CreateRequest) (string, error) {
	var resp struct {
		ID string `json:"task_id"`
	}
	if err := c.post(ctx, "task.create", req, &resp); err != nil {
		return "", err
	}
	if resp.ID == "" {
		return "", errors.New("Manus task.create returned no task_id")
	}
	return resp.ID, nil
}

func (c *Client) Send(ctx context.Context, id, profile string, msg Message, schema json.RawMessage) error {
	var resp struct {
		Status string `json:"status"`
	}
	payload := map[string]any{"task_id": id, "message": msg, "agent_profile": profile}
	if len(schema) > 0 {
		payload["structured_output_schema"] = schema
	}
	if err := c.post(ctx, "task.sendMessage", payload, &resp); err != nil {
		return err
	}
	if resp.Status == "pending_owner_review" {
		return errors.New("message is pending review by the Manus task owner, do not resend it")
	}
	return nil
}

func (c *Client) Stop(ctx context.Context, id string) error {
	return c.post(ctx, "task.stop", map[string]string{"task_id": id}, nil)
}

func (c *Client) ApproveCommand(ctx context.Context, id, event string) error {
	return c.Confirm(ctx, id, event, map[string]any{"accept": true})
}

func (c *Client) Confirm(ctx context.Context, id, event string, input map[string]any) error {
	var res struct {
		Confirmed bool `json:"confirmed"`
	}
	payload := map[string]any{"task_id": id, "event_id": event, "input": input}
	if err := c.post(ctx, "task.confirmAction", payload, &res); err != nil {
		return err
	}
	if !res.Confirmed {
		return errors.New("Manus did not accept the confirmation, check the pending action in Manus")
	}
	return nil
}

type Task struct {
	CreditUsage *int64 `json:"credit_usage,omitempty"`
	Status      string `json:"status"`
	Background  bool   `json:"has_running_background_jobs"`
}

func (c *Client) Detail(ctx context.Context, id string) (Task, error) {
	var resp struct {
		Task Task `json:"task"`
	}
	err := c.get(ctx, "task.detail", url.Values{"task_id": {id}}, &resp)
	if err == nil && resp.Task.Status == "" {
		err = errors.New("Manus task.detail returned no status")
	}
	return resp.Task, err
}

type Attachment struct {
	ContentType string `json:"content_type"`
	Filename    string `json:"filename"`
	URL         string `json:"url"`
	Path        string `json:"path"`
}
type EventMessage struct {
	Content     string       `json:"content"`
	Attachments []Attachment `json:"attachments"`
	Question    struct {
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
	Extraction *Extraction  `json:"structured_output_result"`
	ID         string       `json:"id"`
	Type       string       `json:"type"`
	User       EventMessage `json:"user_message"`
	Assistant  EventMessage `json:"assistant_message"`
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

// Events starts immediately after a durable event ID. Manus includes the
// anchor itself and forbids combining start_event_id with a page cursor.
func (c *Client) Events(ctx context.Context, task, after string, visit func(Event) error) error {
	q := url.Values{"task_id": {task}, "order": {"asc"}, "limit": {"100"}, "verbose": {"true"}}
	if after != "" {
		q.Set("start_event_id", after)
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
				return errors.New("Manus event has no id")
			}
			if e.ID == after || delivered[e.ID] {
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

// Target reads the actual confirmation target, not a model-generated summary.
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
