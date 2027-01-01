package manusacp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
)

func (a *Agent) Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	var result acp.PromptResponse
	if !a.api.Authenticated() {
		return result, acp.NewAuthRequired("set MANUS_API_KEY and restart manus-acp")
	}
	s, err := a.open(req.SessionId, false)
	if err != nil {
		return result, err
	}
	defer s.close()
	var opts taskOptions
	if raw := req.Meta[taskExtension]; len(raw) > 0 {
		if err := json.Unmarshal(raw, &opts); err != nil {
			return result, acp.NewInvalidParams(err.Error())
		}
	}
	if s.TaskID != "" && opts.ProjectID != "" && opts.ProjectID != first(s.BoundProject, s.Target.ProjectID) {
		return result, acp.NewInvalidParams("Manus project changed, start a new session")
	}
	cmd := command(req.Prompt)
	if opts.Interactive && len(cmd) > 0 && !isSync(cmd) {
		return result, acp.NewInvalidParams("use the interactive confirmation to review an action")
	}
	var previous *int64
	if s.TaskID == "" {
		previous = acp.Ptr(int64(0))
	} else if s.Status == "stopped" && !isSync(cmd) {
		previous = s.Credits
	}
	if err = a.submit(ctx, s, req.Prompt, cmd, opts); err != nil {
		if errors.Is(err, context.Canceled) {
			return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil
		}
		return result, err
	}
	result.StopReason, err = a.pollTask(ctx, s, &opts)
	if ctx.Err() != nil {
		// The prompt context is already canceled. Give task.stop its own
		// bounded lifetime and keep the session lock until Manus acknowledges.
		if s.Status == "running" || s.Status == "background" || (s.Status == "waiting" && opts.Interactive) {
			stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if stopErr := a.api.Stop(stop, s.TaskID); stopErr != nil {
				return result, fmt.Errorf("could not stop task %s: %w", s.link(), stopErr)
			}
			s.Status = "cancelled"
			s.WaitEvent = ""
			if err := s.save(); err != nil {
				return result, err
			}
		}
		return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil
	}
	if err != nil {
		if s.Status == "running" || s.Status == "background" || (s.Status == "waiting" && opts.Interactive) {
			return result, fmt.Errorf("send /manus sync to reconnect to %s: %w", s.link(), err)
		}
		return result, fmt.Errorf("%s: %w", s.link(), err)
	}
	if s.Credits != nil && s.Status == "stopped" {
		result.Meta, err = reportCost(ctx, s, previous)
	}
	if err == nil && len(opts.Outputs) > 0 && s.Status == "stopped" {
		if result.Meta == nil {
			result.Meta = make(map[string]json.RawMessage)
		}
		result.Meta[taskExtension] = opts.value
	}
	return result, err
}

func command(blocks []acp.ContentBlock) []string {
	if len(blocks) == 1 && blocks[0].Text != nil {
		fields := strings.Fields(blocks[0].Text.Text)
		if len(fields) > 0 && fields[0] == "/manus" {
			return fields
		}
	}
	return nil
}

func isSync(cmd []string) bool {
	return len(cmd) == 2 && cmd[1] == "sync"
}

func (a *Agent) submit(ctx context.Context, s *session, blocks []acp.ContentBlock, cmd []string, opts taskOptions) error {
	if isSync(cmd) {
		if s.TaskID == "" {
			return acp.NewInvalidParams("there is no Manus task to sync")
		}
		return nil
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	// Once a mutation starts, wait for its bounded HTTP response, even if
	// canceled. We need the new task_id to stop a just-created task.
	writeCtx := context.WithoutCancel(ctx)
	switch {
	case len(cmd) > 0:
		if len(cmd) != 3 || cmd[1] != "approve" || s.Status != "waiting" || s.ApprovalID == "" || cmd[2] != s.ApprovalID {
			return acp.NewInvalidParams("expected /manus sync or /manus approve <pending terminal event ID>")
		}
		if err := a.api.ApproveCommand(writeCtx, s.TaskID, s.ApprovalID); err != nil {
			return err
		}
	case s.Status == "running" || s.Status == "background" || (s.Status == "waiting" && opts.Interactive):
		return fmt.Errorf("an earlier turn is still being tracked, send /manus sync before continuing: %s", s.link())
	default:
		var env *manus.Environment
		var err error
		if s.TaskID == "" {
			env, err = a.api.Resolve(ctx, s.device(), s.Cwd)
			if err != nil {
				return err
			}
		} else if s.Status == "cancelled" {
			// task.stop may have appended user_stop after the previous poll
			// was interrupted. Do not apply it to the follow-up.
			if err := a.api.Events(ctx, s.TaskID, s.LastEvent, func(e manus.Event) error {
				s.LastEvent = e.ID
				return nil
			}); err != nil {
				return err
			}
		}
		msg, err := a.message(ctx, s.Cwd, blocks)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.TaskID == "" {
			s.BoundProject = first(opts.ProjectID, s.Target.ProjectID)
			s.TaskID, err = a.api.Create(writeCtx, manus.CreateRequest{
				Message: msg, Profile: s.Profile, ProjectID: s.BoundProject, Schema: opts.schema(),
				Environment: env, Interactive: true, AsyncTitle: true,
			})
		} else {
			err = a.api.Send(writeCtx, s.TaskID, s.Profile, msg, opts.schema())
		}
		if err != nil {
			return err
		}
	}
	s.WaitEvent = ""
	s.ApprovalID = ""
	s.Status = "running"
	if err := s.save(); err != nil {
		return fmt.Errorf("Manus accepted the message but saving the session failed, check %s: %w", s.link(), err)
	}
	return nil
}
