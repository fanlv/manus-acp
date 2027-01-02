package turn

import (
	"cmp"
	"context"
	"reflect"
	"regexp"
	"time"

	"github.com/fanlv/manus-acp/internal/content"
	"github.com/fanlv/manus-acp/internal/manus"
	"github.com/fanlv/manus-acp/internal/session"
)

const (
	awaitUserMessage = "user_message"
	awaitTurnStatus  = "status_update"
)

// Manus can append a 22-character ID and an optional sequence number when
// copying a message into the event log. Keep the raw ID for pagination.
var copiedMessageID = regexp.MustCompile(`^([[:alnum:]]{22})[[:alnum:]]{22}(-[0-9]+)?$`)

type messageHistory map[string][]manus.Event

func (history messageHistory) isCopy(ctx context.Context, api *manus.Client, taskID string, e manus.Event, incremental bool) bool {
	if e.Timestamp == 0 || (e.Type != "assistant_message" && e.Type != "user_message") {
		return false
	}
	id := e.ID
	if parts := copiedMessageID.FindStringSubmatch(e.ID); parts != nil {
		id = parts[1]
	}
	if id != e.ID && len(history[id]) == 0 && incremental {
		// The original may be before the saved cursor after resume. Verify
		// it in the same task, and deliver this event if it cannot be verified.
		if original, err := api.Target(ctx, taskID, id); err == nil {
			history[id] = append(history[id], original)
		}
	}
	for _, previous := range history[id] {
		if previous.ID == e.ID {
			return false
		}
		previous.ID = e.ID
		if reflect.DeepEqual(previous, e) {
			return true
		}
	}
	history[id] = append(history[id], e)
	return false
}

// Transient details belong to this turn only. They can contain user data
// and are intentionally excluded from the session file.
type progress struct {
	wait       manus.Waiting
	question   manus.AssistantMessage
	questionID string
	extraction *manus.Extraction
	failure    string
	stopped    bool

	nextCheck      time.Time
	idlePolls      int
	staleChecks    int
	pendingStatus  string
	resultDeadline time.Time
}

func (p *progress) observe(e manus.Event) {
	switch e.Type {
	case "user_message":
		*p = progress{}
	case "assistant_message":
		p.question, p.questionID = e.Assistant, e.ID
	case "structured_output_result":
		p.extraction = e.Extraction
	case "status_update":
		p.wait = e.Status.Detail
	case "error_message":
		p.failure = cmp.Or(e.Error.Content, e.Error.Type, "Manus task failed")
	}
}

// Only a reply to this turn can unlock the fallback when a stop is missing.
// Compare server times at task.detail's second precision.
func trackReply(s *session.Session, e manus.Event) {
	if s.AwaitingEvent != awaitTurnStatus {
		return
	}
	if e.Type != "assistant_message" && e.Type != "structured_output_result" {
		return
	}
	if e.Assistant.DeliveryKind == "opening" || e.Assistant.DeliveryKind == "progress" {
		s.PendingReplyAt = nil
		return
	}
	at := int64(e.Timestamp) / 1000
	s.PendingReplyAt = &at
}

func (r *Runner) readEvents(ctx context.Context, s *session.Session, p *progress, messages messageHistory, replay, interactive bool) error {
	after, checkpoint := s.LastEvent, ""
	if replay {
		after, checkpoint = "", after
	}
	return r.API.EventsFrom(ctx, s.TaskID, after, func(e manus.Event) error {
		copied := messages.isCopy(ctx, r.API, s.TaskID, e, after != "")
		// Older sessions saved only the cursor. Recover the reply marker
		// from that event without re-emitting it on sync.
		if !copied && e.ID == s.LastEvent && s.PendingReplyAt == nil {
			trackReply(s, e)
		}
		if e.ID == after {
			return nil
		}
		beforeUserMessage := s.AwaitingEvent == awaitUserMessage && e.Type != "user_message"
		// A request to authorize a tool is not an execution. The interactive
		// card handles it. Actual execution events still enter the timeline.
		confirmation := interactive && e.Type == "tool_used" && e.Tool.Status == "pending_confirmation"
		if !copied && (replay || !beforeUserMessage) && !confirmation {
			for _, update := range content.Updates(e, replay) {
				if err := s.Notify(ctx, update); err != nil {
					return err
				}
			}
		}
		// The saved state can be newer than the replayed events, for example
		// when Manus has acknowledged a follow-up that is not in the log yet.
		if checkpoint != "" {
			if !copied && s.Status == "waiting" && (e.Type != "status_update" || e.ID == s.WaitEvent) {
				p.observe(e)
			}
			if e.ID == checkpoint {
				checkpoint = ""
			}
			return nil
		}
		s.LastEvent = e.ID
		if copied || beforeUserMessage {
			return nil
		}
		p.observe(e)
		trackReply(s, e)
		switch e.Type {
		case "user_message":
			s.SetStatus("running")
			s.PendingReplyAt = nil
			s.OutputEvent = ""
			if s.AwaitingEvent == awaitUserMessage {
				s.AwaitingEvent = awaitTurnStatus
			}
		case "status_update":
			s.SetStatus(e.Status.State)
			p.stopped = s.Status == "stopped"
			if s.Status == "waiting" {
				s.WaitEvent = e.ID
			}
		case "user_stop":
			s.SetStatus("cancelled")
		case "error_message":
			s.SetStatus("error")
		case "structured_output_result":
			s.OutputEvent = e.ID
		}
		return nil
	})
}

// Replay emits the transcript but advances persisted state only past the saved cursor.
func (r *Runner) Replay(ctx context.Context, s *session.Session) error {
	var history progress
	before := s.State
	if err := r.readEvents(ctx, s, &history, make(messageHistory), true, false); err != nil {
		return err
	}
	if history.stopped && s.Status == "stopped" {
		// A newly replayed stop may still have background work attached.
		task, err := r.API.Detail(ctx, s.TaskID)
		if err != nil {
			return err
		}
		if err := applyTaskStatus(s, task); err != nil {
			return err
		}
	}
	if s.Status == "waiting" {
		if err := r.waiting(ctx, s, history.wait, history.questionID != ""); err != nil {
			return err
		}
	}
	if s.State != before {
		return s.Save()
	}
	return nil
}
