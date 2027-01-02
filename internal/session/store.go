// Package session stores ACP session metadata and serializes access across processes.
package session

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"github.com/eino-contrib/acp"
	"github.com/eino-contrib/acp/conn"
	"github.com/gofrs/flock"
)

// Store belongs to one ACP connection. Only sessions created or restored
// on this connection can be used for prompts and configuration changes.
type Store struct {
	Client  *conn.AgentConnection
	dir     string
	target  Target
	profile string
	loaded  sync.Map
}

func NewStore(dir string, target Target, profile string) (*Store, error) {
	if profile == "" {
		profile = "standard"
	}
	if !ValidProfile(profile) {
		return nil, fmt.Errorf("unsupported Manus profile %q", profile)
	}
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(home, ".manus-acp", "sessions")
	}
	if !filepath.IsAbs(dir) {
		return nil, errors.New("state directory must be an absolute path")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &Store{dir: dir, target: target, profile: profile}, nil
}

type Session struct {
	State
	ID     acp.SessionID
	client *conn.AgentConnection
	path   string
	lock   *flock.Flock
}

var sessionID = regexp.MustCompile("^[A-Z2-7]{26,64}$")

func (store *Store) Create(cwd string) (*Session, error) {
	if !filepath.IsAbs(cwd) {
		return nil, acp.ErrInvalidParams("cwd must be absolute")
	}
	s := &Session{
		ID:     acp.SessionID(rand.Text()),
		client: store.Client,
		State:  State{Cwd: cwd, Target: store.target, Profile: store.profile},
	}
	s.path = filepath.Join(store.dir, string(s.ID)+".json")
	if err := s.Save(); err != nil {
		return nil, err
	}
	store.loaded.Store(s.ID, true)
	return s, nil
}

// Restore checks the workspace and finishes any replay before allowing prompts.
func (store *Store) Restore(id acp.SessionID, cwd string, replay func(*Session) error) (*Session, error) {
	s, err := store.lock(id)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	if s.Cwd != cwd {
		return nil, acp.ErrInvalidParams("session belongs to a different working directory")
	}
	if replay != nil && s.TaskID != "" {
		if err := replay(s); err != nil {
			return nil, err
		}
	}
	store.loaded.Store(id, true)
	return s, nil
}

// Open holds an exclusive lock until the caller invokes Close.
func (store *Store) Open(id acp.SessionID) (*Session, error) {
	if _, ok := store.loaded.Load(id); !ok {
		return nil, acp.ErrInvalidParams("resume or load this session first")
	}
	return store.lock(id)
}

// The lock is independent of the atomically replaced state file. This also
// serializes a reconnect from another ACP process with a still-active turn.
func (store *Store) lock(id acp.SessionID) (*Session, error) {
	if !sessionID.MatchString(string(id)) {
		return nil, acp.ErrInvalidParams("invalid sessionId")
	}
	path := filepath.Join(store.dir, string(id)+".json")
	lock := sessionLock(path)
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("session already in use")
	}
	s := &Session{ID: id, path: path, lock: lock, client: store.Client}
	data, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(data, &s.State)
	}
	if err != nil {
		s.Close()
		return nil, fmt.Errorf("load session %s: %w", id, err)
	}
	if s.Target != store.target || !ValidProfile(s.Profile) || !filepath.IsAbs(s.Cwd) {
		s.Close()
		return nil, errors.New("session state invalid or execution target changed, start a new session")
	}
	return s, nil
}

func sessionLock(path string) *flock.Flock {
	return flock.New(path+".lock", flock.SetPermissions(0600))
}

func (s *Session) Close() { _ = s.lock.Unlock() }

func (s *Session) BeginTurn(awaitingEvent string) error {
	s.SetStatus("running")
	s.AwaitingEvent = awaitingEvent
	s.PendingReplyAt = nil
	s.OutputEvent = ""
	if err := s.Save(); err != nil {
		return fmt.Errorf("failed to save the session after Manus accepted the request, check %s: %w", s.Link(), err)
	}
	return nil
}

func (s *Session) Save() error {
	data, err := json.Marshal(s.State)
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

func (s *Session) Notify(ctx context.Context, update acp.SessionUpdate) error {
	if s.client == nil {
		return errors.New("missing ACP connection")
	}
	return s.client.SessionUpdate(ctx, acp.SessionNotification{SessionID: s.ID, Update: update})
}

func (s *Session) Confirm(ctx context.Context, card any) (json.RawMessage, error) {
	if s.client == nil {
		return nil, errors.New("missing ACP connection")
	}
	return s.client.CallExtRequest(ctx, "_manus/confirm", card)
}
