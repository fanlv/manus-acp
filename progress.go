package manusacp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
)

// Transient details belong to this turn only. They can contain user data
// and are intentionally excluded from the session file.
type progress struct {
	wait       manus.Waiting
	question   manus.EventMessage
	questionID string
	extraction *manus.Extraction
	failure    string
	answered   bool
}

func (a *Agent) readEvents(ctx context.Context, s *session, p *progress, replay, interactive bool) error {
	return a.api.Events(ctx, s.TaskID, s.LastEvent, func(e manus.Event) error {
		// A request to authorize a tool is not an execution. The interactive
		// card handles it. Actual execution events still enter the timeline.
		if !interactive || e.Type != "tool_used" || e.Tool.Status != "pending_confirmation" {
			if err := emitEvent(ctx, s.id, e, replay); err != nil {
				return err
			}
		}
		switch e.Type {
		case "user_message":
			s.Status = "running"
			*p = progress{}
		case "assistant_message":
			p.answered = true
			p.question, p.questionID = e.Assistant, e.ID
		case "structured_output_result":
			p.extraction = e.Extraction
		case "status_update":
			s.Status = e.Status.State
			p.wait = e.Status.Detail
			if s.Status == "waiting" {
				s.WaitEvent = e.ID
			}
		case "user_stop":
			s.Status = "cancelled"
		case "error_message":
			p.failure = first(e.Error.Content, e.Error.Type, "Manus task failed")
			s.Status = "error"
		}
		if s.Status != "waiting" {
			s.WaitEvent = ""
			s.ApprovalID = ""
		}
		s.LastEvent = e.ID
		return nil
	})
}

// If a later page or the task detail request fails, keep the last delivered
// event. The next sync must check completion before accepting another turn.
func (s *session) interrupted(before state, err error) error {
	if before.LastEvent == s.LastEvent {
		return err
	}
	s.Status = "running"
	s.ApprovalID = ""
	return errors.Join(err, s.save())
}

// Drain all pages before interpreting the last status. A stopped event can
// precede the final answer or be superseded by a background job.
func (a *Agent) pollTask(ctx context.Context, s *session, opts *taskOptions) (acp.StopReason, error) {
	var p progress
	var nextCheck, resultDeadline time.Time
	var stoppedOnce, waitingOnce bool
	for {
		before := s.state
		if err := a.readEvents(ctx, s, &p, false, opts.Interactive); err != nil {
			return "", s.interrupted(before, err)
		}
		idle := s.LastEvent == before.LastEvent
		if !idle {
			stoppedOnce = false
		}
		if p.failure != "" {
			s.Status = "error"
		}

		// If only task.detail has caught up, allow another read of the event
		// log before finishing. A follow-up may still show the previous stop.
		if s.Status == "stopped" || (idle && !time.Now().Before(nextCheck)) {
			task, err := a.api.Detail(ctx, s.TaskID)
			if err != nil {
				return "", s.interrupted(before, err)
			}
			nextCheck = time.Now().Add(10 * time.Second)
			switch task.Status {
			case "deleted":
				return "", errors.New("Manus task was deleted")
			case "stopped":
				switch {
				case task.Background:
					s.Status = "background"
				case s.Status == "running" && !stoppedOnce:
					stoppedOnce = true
					nextCheck = time.Time{}
				default:
					s.Status = "stopped"
					// Only a confirmed terminal reading can be the next baseline.
					// A missing field means unknown, including on a follow-up.
					s.Credits = task.CreditUsage
				}
			case "running":
				stoppedOnce = false
				s.Status = "running"
			case "waiting":
				// After a reply, detail may still refer to the previous wait.
				// Give the event log a chance to deliver the new status.
				if opts.Interactive && s.Status != "waiting" && !waitingOnce {
					waitingOnce = true
					nextCheck = time.Time{}
				} else {
					s.Status = task.Status
				}
			case "error":
				s.Status = task.Status
			default:
				return "", fmt.Errorf("unrecognized task.detail status %q", task.Status)
			}
		}
		if s.Status == "waiting" {
			if opts.Interactive {
				if err := s.save(); err != nil {
					return "", err
				}
				if p.wait.Type == "" && s.WaitEvent != "" {
					event, err := a.api.Target(ctx, s.TaskID, s.WaitEvent)
					if err != nil {
						return "", err
					}
					p.wait = event.Status.Detail
				}
				if err := a.interact(ctx, s, &p); err != nil {
					return "", err
				}
				if s.Status == "running" {
					p = progress{}
				}
				waitingOnce = false
				nextCheck = time.Time{}
				continue
			} else if idle && before.Status == "waiting" {
				if err := notify(ctx, s.id, acp.UpdateAgentMessageText("Manus is still waiting for your input: "+s.link())); err != nil {
					return "", err
				}
			} else if err := a.waiting(ctx, s, p.wait, p.answered); err != nil {
				return "", err
			}
		} else {
			s.WaitEvent = ""
			s.ApprovalID = ""
		}
		if s.state != before {
			if err := s.save(); err != nil {
				return "", err
			}
		}
		switch s.Status {
		case "error":
			return "", errors.New(first(p.failure, "Manus task failed"))
		case "cancelled":
			return acp.StopReasonCancelled, nil
		case "waiting":
			return acp.StopReasonEndTurn, nil
		case "stopped":
			if len(opts.Outputs) == 0 {
				return acp.StopReasonEndTurn, nil
			}
			// Extraction may arrive in a separate page or poll after stopped.
			if p.extraction != nil {
				if !p.extraction.Success {
					return "", fmt.Errorf("Manus structured output: %s", first(p.extraction.Error, "extraction failed"))
				}
				if len(p.extraction.Value) == 0 {
					return "", errors.New("Manus returned no structured value")
				}
				opts.value = p.extraction.Value
				return acp.StopReasonEndTurn, nil
			}
			if resultDeadline.IsZero() {
				resultDeadline = time.Now().Add(90 * time.Second)
			}
			if time.Now().After(resultDeadline) {
				return "", errors.New("Manus stopped without returning structured_output_result")
			}
		case "running", "background":
		default:
			return "", fmt.Errorf("unrecognized Manus status %q", s.Status)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(a.poll):
		}
	}
}

// Manus reports cumulative task credits, not token counts or a cash price.
// The first known reading for an older session cannot be attributed to a turn.
func reportCost(ctx context.Context, s *session, previous *int64) (map[string]json.RawMessage, error) {
	total := *s.Credits
	usage := struct {
		TaskID          string `json:"taskId"`
		Total           int64  `json:"totalCredits"`
		Delta           *int64 `json:"deltaCredits,omitempty"`
		TokensAvailable bool   `json:"tokensAvailable"`
	}{TaskID: s.TaskID, Total: total}
	if previous != nil {
		usage.Delta = acp.Ptr(total - *previous)
	}
	data, err := json.Marshal(usage)
	if err != nil {
		return nil, err
	}
	meta := map[string]json.RawMessage{"io.github.fanlv.manus-acp/usage": data}
	err = notify(ctx, s.id, acp.SessionUpdate{UsageUpdate: &acp.SessionUsageUpdate{
		SessionUpdate: "usage_update", Meta: meta,
		Cost: &acp.Cost{Amount: float64(total), Currency: "credits"},
	}})
	return meta, err
}
