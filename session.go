package manusacp

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
	"github.com/gofrs/flock"
)

// Bind a session to its original execution target. A new configuration must
// never silently send a prompt to an old machine.
type target struct {
	API       string            `json:"api"`
	ProjectID string            `json:"project_id,omitempty"`
	Device    manus.Environment `json:"device"`
}

type state struct {
	Cwd    string `json:"cwd"`
	Target target `json:"target"`
	// The launcher target stays immutable across resume. An unpinned
	// session can select a device until task.create binds the task to it.
	Selection manus.Environment `json:"selection,omitzero"`
	// The project cannot be changed after task.create.
	BoundProject string `json:"bound_project,omitempty"`
	Credits      *int64 `json:"credits,omitempty"`
	Profile      string `json:"profile"`
	TaskID       string `json:"task_id,omitempty"`
	LastEvent    string `json:"last_event,omitempty"`
	Status       string `json:"status,omitempty"`
	// Re-fetch the waiting status on sync without persisting a command or answer.
	WaitEvent string `json:"wait_event,omitempty"`
	// Set only after displaying the actual command for review.
	ApprovalID string `json:"approval_id,omitempty"`
}

type session struct {
	state
	id   acp.SessionId
	path string
	lock *flock.Flock
}

var sessionID = regexp.MustCompile("^[A-Z2-7]{26,64}$")

func (a *Agent) newSession(cwd string) (*session, error) {
	if !filepath.IsAbs(cwd) {
		return nil, acp.NewInvalidParams("cwd must be absolute")
	}
	s := &session{
		id:    acp.SessionId(rand.Text()),
		state: state{Cwd: cwd, Target: a.target, Profile: a.profile},
	}
	s.path = filepath.Join(a.dir, string(s.id)+".json")
	if err := s.save(); err != nil {
		return nil, err
	}
	a.loaded.Store(s.id, true)
	return s, nil
}

// The lock is independent of the atomically replaced state file. This also
// serializes a reconnect from another ACP process with a still-active turn.
func (a *Agent) open(id acp.SessionId, restore bool) (*session, error) {
	if !sessionID.MatchString(string(id)) {
		return nil, acp.NewInvalidParams("invalid sessionId")
	}
	if _, ok := a.loaded.Load(id); !restore && !ok {
		return nil, acp.NewInvalidParams("resume or load this session first")
	}
	path := filepath.Join(a.dir, string(id)+".json")
	lock := flock.New(path+".lock", flock.SetPermissions(0600))
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("session already in use")
	}
	s := &session{id: id, path: path, lock: lock}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &s.state)
	}
	if err != nil {
		s.close()
		return nil, fmt.Errorf("load session %s: %w", id, err)
	}
	if s.Target != a.target || !validProfile(s.Profile) || !filepath.IsAbs(s.Cwd) {
		s.close()
		return nil, errors.New("session state invalid or execution target changed, start a new session")
	}
	return s, nil
}

func (s *session) close() { _ = s.lock.Unlock() }

func (s *session) save() error {
	data, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), ".session-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), s.path)
}
