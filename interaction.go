package manusacp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
)

const taskExtension = "io.github.fanlv.manus-acp/task"

type taskOptions struct {
	Interactive bool     `json:"interactive"`
	ProjectID   string   `json:"projectId"`
	Outputs     []string `json:"outputs"`
	value       json.RawMessage
}

// Sophia's Graph variables are strings. Extraction is armed once for each
// prompt and survives questions and action confirmations until finish.
func (o taskOptions) schema() json.RawMessage {
	if len(o.Outputs) == 0 {
		return nil
	}
	props := map[string]any{}
	for _, key := range o.Outputs {
		props[key] = map[string]string{"type": "string"}
	}
	data, _ := json.Marshal(map[string]any{"type": "object", "properties": props, "required": o.Outputs, "additionalProperties": false})
	return data
}

func (a *Agent) HandleExtensionMethod(ctx context.Context, method string, _ json.RawMessage) (any, error) {
	if method != "_manus/projects" {
		return nil, acp.NewMethodNotFound(method)
	}
	if !a.api.Authenticated() {
		return nil, acp.NewAuthRequired("configure the Manus API key first")
	}
	projects, err := a.api.Projects(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"projects": projects}, nil
}

type interaction struct {
	SessionID   acp.SessionId `json:"sessionId"`
	Kind        string        `json:"kind"`
	Description string        `json:"description,omitempty"`
	Options     []string      `json:"options,omitempty"`
	Multiple    bool          `json:"multiple,omitempty"`
	Command     string        `json:"command,omitempty"`
	Directory   string        `json:"directory,omitempty"`
	URL         string        `json:"url"`
}

// Only an explicitly negotiated client can answer this reverse request.
// Ordinary ACP permission handlers may auto-grant, so never use them here.
func (a *Agent) interact(ctx context.Context, s *session, p *progress) error {
	w := p.wait
	card := interaction{SessionID: s.id, Kind: "external", Description: w.Description, URL: s.link()}
	switch w.Type {
	case "messageAskUser", "cascadeAskUser":
		q := p.question
		// A question need not have an action ID. Use the actual assistant
		// message when present, including when the wait names a tool event.
		if w.ID != "" && p.questionID == "" {
			target, err := a.api.Target(ctx, s.TaskID, w.ID)
			if err != nil {
				return err
			}
			if target.Type == "assistant_message" {
				q = target.Assistant
			}
		}
		card.Kind = "question"
		card.Description = first(q.Content, w.Description)
		card.Options = q.Question.Options
		card.Multiple = q.Question.Mode == "multiple"
	case "terminalExecute", "apiHighCreditNotice":
		if w.ID != "" {
			command, dir, err := a.api.Command(ctx, s.TaskID, w.ID)
			if err != nil {
				card.Description = err.Error()
				break
			}
			card.Kind = w.Type
			card.Command, card.Directory = command, dir
		}
	}

	peer, ok := acp.AgentSideConnectionFromContext(ctx)
	if !ok {
		return errors.New("missing ACP connection")
	}
	raw, err := peer.CallExtension(ctx, "_manus/confirm", card)
	if err != nil {
		return err
	}
	var choice struct {
		Action string `json:"action"`
		Text   string `json:"text"`
	}
	if err = json.Unmarshal(raw, &choice); err != nil {
		return err
	}
	if choice.Action == "sync" {
		return nil
	}

	// Someone may have resolved the same wait on the Manus website.
	stale := false
	if err = a.api.Events(ctx, s.TaskID, s.LastEvent, func(e manus.Event) error {
		switch e.Type {
		case "user_message", "user_stop", "error_message":
			stale = true
		case "status_update":
			if e.Status.State != "waiting" || e.Status.Detail.ID != w.ID || e.Status.Detail.Type != w.Type {
				stale = true
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if stale {
		return nil
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	write := context.WithoutCancel(ctx)
	text := strings.TrimSpace(choice.Text)
	var summary string
	switch {
	case card.Kind == "question" && choice.Action == "answer" && text != "":
		err = a.api.Send(write, s.TaskID, s.Profile, manus.Message{Content: []manus.Part{{Type: "text", Text: text}}}, nil)
		summary = "Answer: " + text
	case card.Kind == "terminalExecute" && choice.Action == "accept":
		err = a.api.ApproveCommand(write, s.TaskID, w.ID)
		summary = "Command approved once."
	case card.Kind == "terminalExecute" && choice.Action == "reject":
		// terminalExecute documents accept:true only. A normal message skips it.
		err = a.api.Send(write, s.TaskID, s.Profile, manus.Message{Content: []manus.Part{{Type: "text", Text: "Skip this command. Do not run it."}}}, nil)
		summary = "Command skipped."
	case card.Kind == "apiHighCreditNotice" && (choice.Action == "accept" || choice.Action == "reject"):
		err = a.api.Confirm(write, s.TaskID, w.ID, map[string]any{"action": choice.Action})
		summary = "High-credit operation: " + choice.Action
	default:
		return errors.New("invalid Manus confirmation")
	}
	if err != nil {
		return err
	}
	s.Status = "running"
	s.WaitEvent = ""
	s.ApprovalID = ""
	if err = s.save(); err != nil {
		return fmt.Errorf("Manus accepted the response but saving the session failed: %w", err)
	}
	return notify(ctx, s.id, acp.UpdateAgentMessageText(summary+"\n\n"))
}
