package turn

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/eino-contrib/acp"
	"github.com/fanlv/manus-acp/internal/manus"
	"github.com/fanlv/manus-acp/internal/session"
)

const (
	followupQuietPolls = 3
	maxStaleChecks     = 5
)

// Drain all pages before interpreting the last status. A stopped event can
// precede the final answer or be superseded by a background job.
func (r *Runner) pollTask(ctx context.Context, s *session.Session, opts *taskOptions) (acp.StopReason, error) {
	var p progress
	messages := make(messageHistory)
	for {
		before := s.State
		if err := r.readEvents(ctx, s, &p, messages, false, opts.Interactive); err != nil {
			return "", interrupted(s, before, err)
		}
		idle := s.LastEvent == before.LastEvent
		if err := r.refreshStatus(ctx, s, &p, idle, opts.Interactive); err != nil {
			return "", interrupted(s, before, err)
		}
		if s.Status == "waiting" {
			if err := r.handleWait(ctx, s, &p, opts.Interactive, idle && before.Status == "waiting"); err != nil {
				return "", err
			}
			if opts.Interactive {
				continue
			}
		}
		if s.State != before {
			if err := s.Save(); err != nil {
				return "", err
			}
		}

		switch s.Status {
		case "error":
			return "", errors.New(cmp.Or(p.failure, "Manus task failed"))
		case "cancelled":
			return acp.StopReasonCancelled, nil
		case "waiting":
			return acp.StopReasonEndTurn, nil
		case "stopped":
			if len(opts.Outputs) == 0 {
				return acp.StopReasonEndTurn, nil
			}
			// A separate page or poll may carry the extraction after stopped.
			if p.extraction != nil || s.OutputEvent != "" {
				if err := r.collectResult(ctx, s, opts, p.extraction); err != nil {
					return "", err
				}
				return acp.StopReasonEndTurn, nil
			}
			if p.resultDeadline.IsZero() {
				p.resultDeadline = time.Now().Add(90 * time.Second)
			}
			if time.Now().After(p.resultDeadline) {
				return "", errors.New("missing structured_output_result after Manus stopped")
			}
		case "running", "background":
		default:
			return "", fmt.Errorf("unrecognized Manus status %q", s.Status)
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(r.PollInterval):
		}
	}
}

func (p *progress) shouldCheckStatus(s *session.Session, idle bool) bool {
	if !idle {
		p.idlePolls = 0
		p.staleChecks = 0
		p.pendingStatus = ""
		if s.PendingReplyAt != nil {
			p.nextCheck = time.Time{}
		}
		return s.Status == "stopped"
	}
	p.idlePolls++
	if time.Now().Before(p.nextCheck) {
		return false
	}
	// task.detail has no turn ID. After a follow-up, require a reply
	// from this turn and a quiet log before checking for a missing stop.
	return s.AwaitingEvent == "" ||
		(s.AwaitingEvent == awaitTurnStatus && s.PendingReplyAt != nil && p.idlePolls >= followupQuietPolls)
}

func (r *Runner) refreshStatus(ctx context.Context, s *session.Session, p *progress, idle, interactive bool) error {
	if p.failure != "" {
		s.SetStatus("error")
		return nil
	}
	if !p.shouldCheckStatus(s, idle) {
		return nil
	}

	task, err := r.API.Detail(ctx, s.TaskID)
	if err != nil {
		return err
	}
	if s.PendingReplyAt != nil && task.Status != "running" {
		updated := int64(max(task.UpdatedAt, task.LastActivityAt))
		if updated > 0 && updated < *s.PendingReplyAt {
			// A persistently old snapshot must neither end the turn nor
			// leave the client polling forever. Keep the cursor for sync.
			p.pendingStatus = ""
			p.staleChecks++
			if p.staleChecks >= maxStaleChecks {
				return errors.New("task.detail is still older than the latest Manus reply")
			}
			p.nextCheck = time.Now().Add(2 * r.PollInterval)
			return nil
		}
	}
	p.staleChecks = 0
	// If the snapshot leads the log, allow one more poll for the final
	// message or confirmation details. New events invalidate this observation.
	earlyStop := task.Status == "stopped" && !task.Background && s.Status == "running"
	earlyWait := task.Status == "waiting" && interactive && s.Status != "waiting"
	if (earlyStop || earlyWait) && p.pendingStatus != task.Status {
		p.pendingStatus = task.Status
		p.nextCheck = time.Time{}
		return nil
	}
	p.pendingStatus = ""
	p.nextCheck = time.Now().Add(10 * time.Second)
	return applyTaskStatus(s, task)
}

func applyTaskStatus(s *session.Session, task manus.Task) error {
	switch task.Status {
	case "stopped":
		if task.Background {
			s.SetStatus("background")
			return nil
		}
		// Only a confirmed terminal reading can be the next credit baseline.
		s.Credits = task.CreditUsage
	case "running", "waiting", "error":
	case "deleted":
		return errors.New("the Manus task was deleted")
	default:
		return fmt.Errorf("unrecognized task.detail status %q", task.Status)
	}
	s.SetStatus(task.Status)
	return nil
}

// Keep the last delivered event on partial failure. Preserve the waiting
// event ID for recovery, but require another review before approval.
func interrupted(s *session.Session, before session.State, err error) error {
	if before.LastEvent == s.LastEvent {
		return err
	}
	s.Status = "running"
	s.ApprovalID = ""
	return errors.Join(err, s.Save())
}
