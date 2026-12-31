package manusacp

import (
	"context"
	"errors"
	"fmt"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
)

// Transient details belong to this turn only. They can contain user data
// and are intentionally excluded from the session file.
type progress struct {
	wait     manus.Waiting
	failure  string
	answered bool
}

func (a *Agent) readEvents(ctx context.Context, s *session, p *progress, replay bool) error {
	return a.api.Events(ctx, s.TaskID, s.LastEvent, func(e manus.Event) error {
		if err := emitEvent(ctx, s.id, e, replay); err != nil {
			return err
		}
		switch e.Type {
		case "user_message":
			s.Status = "running"
			*p = progress{}
		case "assistant_message":
			p.answered = true
		case "status_update":
			s.Status = e.Status.State
			p.wait = e.Status.Detail
		case "user_stop":
			s.Status = "cancelled"
		case "error_message":
			p.failure = first(e.Error.Content, e.Error.Type, "Manus task failed")
			s.Status = "error"
		}
		if s.Status != "waiting" {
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
func (a *Agent) pollTask(ctx context.Context, s *session) (acp.StopReason, error) {
	var p progress
	var nextCheck time.Time
	var stoppedOnce bool
	for {
		before := s.state
		if err := a.readEvents(ctx, s, &p, false); err != nil {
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
				}
			case "running":
				stoppedOnce = false
				s.Status = "running"
			case "error", "waiting":
				s.Status = task.Status
			default:
				return "", fmt.Errorf("unrecognized task.detail status %q", task.Status)
			}
		}
		if s.Status == "waiting" {
			if idle && before.Status == "waiting" {
				if err := notify(ctx, s.id, acp.UpdateAgentMessageText("Manus is still waiting for your input: "+s.link())); err != nil {
					return "", err
				}
			} else if err := a.waiting(ctx, s, p.wait, p.answered); err != nil {
				return "", err
			}
		} else {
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
		case "waiting", "stopped":
			return acp.StopReasonEndTurn, nil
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
