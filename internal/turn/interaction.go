package turn

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
	"github.com/fanlv/manus-acp/internal/session"
)

func (r *Runner) handleWait(ctx context.Context, s *session.Session, p *progress, interactive, unchanged bool) error {
	if !interactive && unchanged {
		return s.Notify(ctx, acp.UpdateAgentMessageText("Manus is still waiting for your input: "+s.Link()))
	}
	// An interrupted page may already have advanced past the waiting event.
	if p.wait.Type == "" && s.WaitEvent != "" {
		event, err := r.API.Target(ctx, s.TaskID, s.WaitEvent)
		if err != nil {
			return err
		}
		p.wait = event.Status.Detail
	}
	if !interactive {
		return r.waiting(ctx, s, p.wait, p.questionID != "")
	}
	if err := s.Save(); err != nil {
		return err
	}
	if err := r.interact(ctx, s, p); err != nil {
		return err
	}
	if s.Status == "running" {
		*p = progress{}
	}
	p.nextCheck = time.Time{}
	return nil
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

func (r *Runner) confirmation(ctx context.Context, s *session.Session, p *progress) (interaction, error) {
	w := p.wait
	card := interaction{SessionID: s.ID, Kind: "external", Description: w.Description, URL: s.Link()}
	switch w.Type {
	case "messageAskUser", "cascadeAskUser":
		q := p.question
		// A question need not have an action ID. Use the actual assistant
		// message when present, including when the wait names a tool event.
		if w.ID != "" && p.questionID == "" {
			target, err := r.API.Target(ctx, s.TaskID, w.ID)
			if err != nil {
				return interaction{}, err
			}
			if target.Type == "assistant_message" {
				q = target.Assistant
			}
		}
		card.Kind = "question"
		card.Description = cmp.Or(q.Content, w.Description)
		card.Options = q.Question.Options
		card.Multiple = q.Question.Mode == "multiple"
	case "terminalExecute", "apiHighCreditNotice":
		if w.ID != "" {
			command, dir, err := r.API.Command(ctx, s.TaskID, w.ID)
			if err != nil {
				card.Description = err.Error()
				break
			}
			card.Kind = w.Type
			card.Command, card.Directory = command, dir
		}
	}

	return card, nil
}

// Only an explicitly negotiated client can answer this reverse request.
// Ordinary ACP permission handlers may auto-grant, so never use them here.
func (r *Runner) interact(ctx context.Context, s *session.Session, p *progress) error {
	card, err := r.confirmation(ctx, s, p)
	if err != nil {
		return err
	}
	w := p.wait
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

	changed, err := r.waitChanged(ctx, s, w)
	if err != nil || changed {
		return err
	}
	write := context.WithoutCancel(ctx)
	text := strings.TrimSpace(choice.Text)
	awaitingEvent := awaitTurnStatus
	var summary string
	switch {
	case card.Kind == "question" && choice.Action == "answer" && text != "":
		err = r.API.Send(write, s.TaskID, s.Profile, manus.Message{Content: []manus.Part{{Type: "text", Text: text}}}, nil)
		awaitingEvent = awaitUserMessage
		summary = "Answer: " + text
	case card.Kind == "terminalExecute" && choice.Action == "accept":
		err = r.API.ApproveCommand(write, s.TaskID, w.ID)
		summary = "Command approved once."
	case card.Kind == "terminalExecute" && choice.Action == "reject":
		// terminalExecute documents accept:true only. A normal message skips it.
		err = r.API.Send(write, s.TaskID, s.Profile, manus.Message{Content: []manus.Part{{Type: "text", Text: "Skip this command. Do not run it."}}}, nil)
		awaitingEvent = awaitUserMessage
		summary = "Command skipped."
	case card.Kind == "apiHighCreditNotice" && (choice.Action == "accept" || choice.Action == "reject"):
		err = r.API.Confirm(write, s.TaskID, w.ID, map[string]any{"action": choice.Action})
		summary = "High-credit operation: " + choice.Action
	default:
		return errors.New("invalid Manus confirmation")
	}
	if err != nil {
		return err
	}
	if err = s.BeginTurn(awaitingEvent); err != nil {
		return err
	}
	return s.Notify(ctx, acp.UpdateAgentMessageText(summary+"\n\n"))
}

// Check both kinds of approval against the latest events. Do not advance
// LastEvent here, since the next poll must still deliver those events.
func (r *Runner) waitChanged(ctx context.Context, s *session.Session, w manus.Waiting) (bool, error) {
	stale := false
	if err := r.API.Events(ctx, s.TaskID, s.LastEvent, func(e manus.Event) error {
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
		return false, err
	}
	return stale, ctx.Err()
}

func (r *Runner) waiting(ctx context.Context, s *session.Session, w manus.Waiting, answered bool) error {
	s.ApprovalID = ""
	if w.Type == "messageAskUser" || w.Type == "cascadeAskUser" {
		if answered {
			return nil
		}
		return s.Notify(ctx, acp.UpdateAgentMessageText(cmp.Or(w.Description, "Please answer the question in Manus: "+s.Link())))
	}
	// Some ACP clients automatically allow permission requests. Only a new
	// user prompt with this exact event ID may approve this one command.
	if w.Type == "terminalExecute" && w.ID != "" {
		command, dir, err := r.API.Command(ctx, s.TaskID, w.ID)
		if err == nil {
			text := fmt.Sprintf("Manus requests a terminal command in %q:\n\n%q\n\nTo approve it once, reply with `/manus approve %s`. A different instruction skips the action. [Review in Manus](%s)", dir, command, w.ID, s.Link())
			if err := s.Notify(ctx, acp.UpdateAgentMessageText(text)); err != nil {
				return err
			}
			s.ApprovalID = w.ID
			return nil
		}
	}
	text := fmt.Sprintf("%s\n\n[Review in Manus](%s), then send `/manus sync` to fetch progress. A new instruction skips the pending action.", cmp.Or(w.Description, "Manus needs confirmation."), s.Link())
	return s.Notify(ctx, acp.UpdateAgentMessageText(text))
}
