package manus

import (
	"context"
	"encoding/json"
	"errors"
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
	MainModelID string          `json:"main_model_id,omitempty"`
	SubModelID  string          `json:"sub_model_id,omitempty"`
	Interactive bool            `json:"interactive_mode"`
	Schema      json.RawMessage `json:"structured_output_schema,omitempty"`
	AsyncTitle  bool            `json:"async_title"`
	Environment *Environment    `json:"execution_environment,omitempty"`
}

type SendRequest struct {
	TaskID      string          `json:"task_id"`
	Message     Message         `json:"message"`
	Profile     string          `json:"agent_profile"`
	MainModelID string          `json:"main_model_id,omitempty"`
	SubModelID  string          `json:"sub_model_id,omitempty"`
	Schema      json.RawMessage `json:"structured_output_schema,omitempty"`
}

func (c *Client) Create(ctx context.Context, req CreateRequest) (string, error) {
	var resp struct {
		ID string `json:"task_id"`
	}
	if err := c.post(ctx, "task.create", req, &resp); err != nil {
		return "", err
	}
	if resp.ID == "" {
		return "", errors.New("missing task_id in Manus task.create response")
	}
	return resp.ID, nil
}

func (c *Client) Send(ctx context.Context, req SendRequest) error {
	var resp struct {
		Status string `json:"status"`
	}
	if err := c.post(ctx, "task.sendMessage", req, &resp); err != nil {
		return err
	}
	switch resp.Status {
	case "delivered":
		return nil
	case "pending_owner_review":
		return errors.New("message is pending review by the Manus task owner, do not resend it")
	default:
		return errors.New("unknown delivery status in Manus task.sendMessage response, check /manus sync before resending")
	}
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
		return errors.New("confirmation failed, check the pending action in Manus")
	}
	return nil
}

type Task struct {
	CreditUsage    *int64    `json:"credit_usage,omitempty"`
	Status         string    `json:"status"`
	Background     bool      `json:"has_running_background_jobs"`
	UpdatedAt      timestamp `json:"updated_at"` // Unix seconds
	LastActivityAt timestamp `json:"last_activity_at"`
}

func (c *Client) Detail(ctx context.Context, id string) (Task, error) {
	var resp struct {
		Task Task `json:"task"`
	}
	err := c.get(ctx, "task.detail", url.Values{"task_id": {id}}, &resp)
	if err == nil && resp.Task.Status == "" {
		err = errors.New("missing status in Manus task.detail response")
	}
	return resp.Task, err
}
