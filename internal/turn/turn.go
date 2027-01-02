// Package turn submits prompts, tracks Manus events and replays session history.
package turn

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/eino-contrib/acp"
	"github.com/fanlv/manus-acp/internal/content"
	"github.com/fanlv/manus-acp/internal/manus"
	"github.com/fanlv/manus-acp/internal/session"
)

// Runner is shared across sessions. Each prompt holds its session's lock.
type Runner struct {
	API                *manus.Client
	Files              content.Files
	PollInterval       time.Duration
	DefaultMainModelID string
	DefaultSubModelID  string
}

func (r *Runner) Prompt(ctx context.Context, s *session.Session, req acp.PromptRequest) (acp.PromptResponse, error) {
	var result acp.PromptResponse
	opts, err := parseOptions(req.Meta[TaskExtension])
	if err != nil {
		return result, acp.ErrInvalidParams(err.Error())
	}
	if s.TaskID != "" && opts.ProjectID != "" && opts.ProjectID != cmp.Or(s.BoundProject, s.Target.ProjectID) {
		return result, acp.ErrInvalidParams("Manus project changed, start a new session")
	}
	cmd := command(req.Prompt)
	if opts.Interactive && len(cmd) > 0 && !isSync(cmd) {
		return result, acp.ErrInvalidParams("use the interactive confirmation to review an action")
	}
	var previous *int64
	if s.TaskID == "" {
		previous = new(int64)
	} else if s.Status == "stopped" && !isSync(cmd) {
		previous = s.Credits
	}
	if err = r.submit(ctx, s, req.Prompt, cmd, opts); err != nil {
		if errors.Is(err, context.Canceled) {
			return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil
		}
		return result, err
	}
	result.StopReason, err = r.pollTask(ctx, s, &opts)
	if ctx.Err() != nil {
		if s.Active(opts.Interactive) {
			if err := r.stop(s); err != nil {
				return result, err
			}
		}
		return acp.PromptResponse{StopReason: acp.StopReasonCancelled}, nil
	}
	if err != nil {
		if s.Active(opts.Interactive) {
			return result, fmt.Errorf("send /manus sync to reconnect to %s: %w", s.Link(), err)
		}
		return result, fmt.Errorf("%s: %w", s.Link(), err)
	}
	if s.Status != "stopped" {
		return result, nil
	}
	if s.Credits != nil {
		result.Meta, err = reportCost(ctx, s, previous)
	}
	if err == nil && opts.value != nil {
		if result.Meta == nil {
			result.Meta = make(map[string]any)
		}
		result.Meta[TaskExtension] = opts.value
	}
	return result, err
}

// The prompt context has been canceled. Bound task.stop independently and
// keep the session lock until Manus acknowledges the stop.
func (r *Runner) stop(s *session.Session) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := r.API.Stop(ctx, s.TaskID); err != nil {
		return fmt.Errorf("could not stop task %s: %w", s.Link(), err)
	}
	s.SetStatus("cancelled")
	return s.Save()
}

func command(blocks []acp.ContentBlock) []string {
	if len(blocks) != 1 || blocks[0].Text == nil {
		return nil
	}
	text := strings.TrimSpace(blocks[0].Text.Text)
	if !strings.HasPrefix(text, "/manus") {
		return nil
	}
	fields := strings.Fields(text)
	if fields[0] != "/manus" {
		return nil
	}
	return fields
}

func isSync(cmd []string) bool {
	return len(cmd) == 2 && cmd[1] == "sync"
}

func (r *Runner) submit(ctx context.Context, s *session.Session, blocks []acp.ContentBlock, cmd []string, opts taskOptions) error {
	if isSync(cmd) {
		if s.TaskID == "" {
			return acp.ErrInvalidParams("there is no Manus task to sync")
		}
		return nil
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if len(cmd) > 0 {
		return r.approve(ctx, s, cmd)
	}
	if s.Active(opts.Interactive) {
		return fmt.Errorf("an earlier turn is still being tracked, send /manus sync before continuing: %s", s.Link())
	}
	var env *manus.Environment
	var err error
	if s.TaskID == "" {
		env, err = r.API.Resolve(ctx, s.Device(), s.Cwd)
		if err != nil {
			return err
		}
	} else if s.Status == "cancelled" {
		// task.stop may have appended user_stop after the previous poll
		// was interrupted. Do not apply it to the follow-up.
		if err := r.API.Events(ctx, s.TaskID, s.LastEvent, func(e manus.Event) error {
			s.LastEvent = e.ID
			return nil
		}); err != nil {
			return err
		}
	}
	msg, err := r.Files.Message(ctx, r.API, s.Cwd, blocks)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Wait for the bounded write response even if canceled. We need the
	// task ID to stop a newly created task.
	writeCtx := context.WithoutCancel(ctx)
	if s.TaskID != "" {
		sendMain, nextMain := resolveModel(opts.MainModelID, r.DefaultMainModelID, s.MainModelID, true)
		sendSub, nextSub := resolveModel(opts.SubModelID, r.DefaultSubModelID, s.SubModelID, true)
		if err := r.API.Send(writeCtx, manus.SendRequest{
			TaskID:      s.TaskID,
			Profile:     s.Profile,
			Message:     msg,
			MainModelID: sendMain,
			SubModelID:  sendSub,
			Schema:      opts.schema,
		}); err != nil {
			return err
		}
		s.MainModelID = nextMain
		s.SubModelID = nextSub
		return s.BeginTurn(awaitUserMessage)
	}
	sendMain, nextMain := resolveModel(opts.MainModelID, r.DefaultMainModelID, "", false)
	sendSub, nextSub := resolveModel(opts.SubModelID, r.DefaultSubModelID, "", false)
	s.BoundProject = cmp.Or(opts.ProjectID, s.Target.ProjectID)
	s.TaskID, err = r.API.Create(writeCtx, manus.CreateRequest{
		Message: msg, Profile: s.Profile, ProjectID: s.BoundProject, Schema: opts.schema,
		MainModelID: sendMain, SubModelID: sendSub,
		Environment: env, Interactive: true, AsyncTitle: true,
	})
	if err != nil {
		return err
	}
	s.MainModelID = nextMain
	s.SubModelID = nextSub
	return s.BeginTurn("")
}

// resolveModel decides what model ID to send to Manus and what pinned model to
// keep in session state. On follow-ups, omitting the field preserves the task's
// previous model, so switching back to automatic routing must send "auto".
func resolveModel(requested, fallback, previous string, existing bool) (sendValue, nextState string) {
	if !existing {
		effective := cmp.Or(requested, fallback)
		if effective == "" || effective == "auto" {
			return "", ""
		}
		return effective, effective
	}
	if requested == "auto" {
		return "auto", ""
	}
	effective := cmp.Or(requested, fallback)
	if effective == "" || effective == "auto" {
		if previous != "" {
			return "auto", ""
		}
		return "", ""
	}
	return effective, effective
}

func (r *Runner) approve(ctx context.Context, s *session.Session, cmd []string) error {
	if len(cmd) != 3 || cmd[1] != "approve" || s.Status != "waiting" || s.ApprovalID == "" || cmd[2] != s.ApprovalID {
		return acp.ErrInvalidParams("expected /manus sync or /manus approve <pending terminal event ID>")
	}
	changed, err := r.waitChanged(ctx, s, manus.Waiting{Type: "terminalExecute", ID: s.ApprovalID})
	if err != nil {
		return err
	}
	if changed {
		return acp.ErrInvalidParams("the pending action changed, send /manus sync before approving")
	}
	if err := r.API.ApproveCommand(context.WithoutCancel(ctx), s.TaskID, s.ApprovalID); err != nil {
		return err
	}
	return s.BeginTurn(awaitTurnStatus)
}
