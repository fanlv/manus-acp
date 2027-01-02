package session

import (
	"net/url"

	"github.com/fanlv/manus-acp/internal/manus"
)

// Bind a session to its original execution target. A new configuration must
// never silently send a prompt to an old machine.
type Target struct {
	API       string            `json:"api"`
	ProjectID string            `json:"project_id,omitempty"`
	Device    manus.Environment `json:"device"`
}

// State is the on-disk format. Keep message bodies, results and keys out of it.
type State struct {
	Cwd    string `json:"cwd"`
	Target Target `json:"target"`
	// The launcher target stays immutable across resume. An unpinned
	// session can select a device until task.create binds the task to it.
	Selection manus.Environment `json:"selection,omitzero"`
	// The project cannot be changed after task.create.
	BoundProject string `json:"bound_project,omitempty"`
	Credits      *int64 `json:"credits,omitempty"`
	Profile      string `json:"profile"`
	// Track the last pinned model IDs so clearing back to auto routing sends "auto".
	MainModelID string `json:"main_model_id,omitempty"`
	SubModelID  string `json:"sub_model_id,omitempty"`
	TaskID      string `json:"task_id,omitempty"`
	LastEvent   string `json:"last_event,omitempty"`
	Status      string `json:"status,omitempty"`
	// After a write to an existing task, wait for its new events before
	// interpreting a task.detail snapshot.
	AwaitingEvent string `json:"awaiting_event,omitempty"`
	// A follow-up reply permits idle status checks, including after resume.
	// Nil means no reply yet. Zero means Manus omitted its timestamp.
	PendingReplyAt *int64 `json:"pending_reply_at,omitempty"`
	// Re-fetch the waiting status on sync without persisting a command or answer.
	WaitEvent string `json:"wait_event,omitempty"`
	// Recover an already delivered extraction after an interrupted poll.
	OutputEvent string `json:"output_event,omitempty"`
	// Set only after displaying the actual command for review.
	ApprovalID string `json:"approval_id,omitempty"`
}

func ValidProfile(v string) bool {
	switch v {
	case "standard", "lite", "flex", "max", "max-medium", "max-high", "max-extra", "max-ultra":
		return true
	}
	return false
}

func (s *State) Device() manus.Environment {
	if s.Target.Device.DeviceID != "" {
		return s.Target.Device
	}
	return s.Selection
}

func (s *State) Link() string {
	return "https://manus.im/app/" + url.PathEscape(s.TaskID)
}

func (s *State) Active(interactive bool) bool {
	return s.Status == "running" || s.Status == "background" || (s.Status == "waiting" && interactive)
}

func (s *State) SetStatus(status string) {
	s.Status = status
	if status != "running" {
		s.AwaitingEvent = ""
		s.PendingReplyAt = nil
	}
	if status != "waiting" {
		s.WaitEvent = ""
		s.ApprovalID = ""
	}
}
