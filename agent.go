// Package manusacp exposes Manus API v2 tasks as an ACP agent.
package manusacp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
)

// Config configures a single ACP connection. The zero execution target uses
// the Manus cloud sandbox. No files are read from the workspace by default.
type Config struct {
	APIKey           string
	BaseURL          string
	StateDir         string
	ProjectID        string
	Profile          string
	DeviceID         string
	WorkingDirectory string
	Worktree         bool
	AllowFileLinks   bool
	FileLinkRoot     string
	DiscoverDevices  bool
	PollInterval     time.Duration
}

type Agent struct {
	api             *manus.Client
	dir, profile    string
	target          target
	allowFileLinks  bool
	fileLinkRoot    string
	discoverDevices bool
	devices         deviceCache
	poll            time.Duration
	loaded          sync.Map
}

var (
	_ acp.Agent               = (*Agent)(nil)
	_ acp.AgentLoader         = (*Agent)(nil)
	_ acp.AgentSessionResumer = (*Agent)(nil)
	_ acp.AgentSessionConfig  = (*Agent)(nil)
)

// Version is set by the release build.
var Version = "dev"

func New(cfg Config) (*Agent, error) {
	client, err := manus.New(cfg.BaseURL, cfg.APIKey)
	if err != nil {
		return nil, err
	}
	if cfg.Profile == "" {
		cfg.Profile = "standard"
	}
	if !validProfile(cfg.Profile) {
		return nil, fmt.Errorf("unsupported Manus profile %q", cfg.Profile)
	}
	if cfg.DeviceID == "" && (cfg.Worktree || cfg.WorkingDirectory != "") {
		return nil, errors.New("working-directory and worktree require a device ID")
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = 2 * time.Second
	}
	if cfg.PollInterval < 0 {
		return nil, errors.New("poll interval must be positive")
	}
	if cfg.StateDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		cfg.StateDir = filepath.Join(home, ".manus-acp", "sessions")
	}
	if !filepath.IsAbs(cfg.StateDir) {
		return nil, errors.New("state directory must be an absolute path")
	}
	if cfg.FileLinkRoot != "" && !filepath.IsAbs(cfg.FileLinkRoot) {
		return nil, errors.New("file link root must be an absolute path")
	}
	if err := os.MkdirAll(cfg.StateDir, 0700); err != nil {
		return nil, err
	}
	return &Agent{
		api:             client,
		dir:             cfg.StateDir,
		profile:         cfg.Profile,
		poll:            cfg.PollInterval,
		allowFileLinks:  cfg.AllowFileLinks,
		fileLinkRoot:    cfg.FileLinkRoot,
		discoverDevices: cfg.DiscoverDevices,
		target: target{
			API:       client.BaseURL(),
			ProjectID: cfg.ProjectID,
			Device: manus.Environment{
				DeviceID:  cfg.DeviceID,
				Directory: cfg.WorkingDirectory,
				Worktree:  cfg.Worktree,
			},
		},
	}, nil
}

func (a *Agent) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	prompt := acp.PromptCapabilities{Image: true, Audio: true, EmbeddedContext: true,
		Meta: map[string]json.RawMessage{taskExtension: json.RawMessage("true")}}
	if a.fileLinkRoot != "" {
		// Only the launcher can grant access to staged attachments outside cwd.
		prompt.Meta["io.github.fanlv.manus-acp/fileLinks"] = json.RawMessage("true")
	}
	return acp.InitializeResponse{
		ProtocolVersion: acp.ProtocolVersion(acp.WireProtocolVersion),
		AgentInfo:       &acp.Implementation{Name: "manus-acp", Title: acp.Ptr("Manus"), Version: Version},
		AuthMethods:     []acp.AuthMethod{},
		AgentCapabilities: acp.AgentCapabilities{
			LoadSession:         true,
			SessionCapabilities: acp.SessionCapabilities{Resume: &acp.SessionResumeCapabilities{}},
			PromptCapabilities:  prompt,
		},
	}, nil
}

// A model probe must never create a paid Manus task.
func (a *Agent) NewSession(ctx context.Context, req acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	s, err := a.newSession(req.Cwd)
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	return acp.NewSessionResponse{SessionId: s.id, ConfigOptions: a.sessionOptions(ctx, s)}, nil
}

func (a *Agent) restore(ctx context.Context, id acp.SessionId, cwd string, replay bool) ([]acp.SessionConfigOption, error) {
	s, err := a.open(id, true)
	if err != nil {
		return nil, err
	}
	defer s.close()
	if s.Cwd != cwd {
		return nil, acp.NewInvalidParams("session belongs to a different working directory")
	}
	if replay && s.TaskID != "" {
		var history progress
		before := s.state
		s.LastEvent = ""
		if err := a.readEvents(ctx, s, &history, true, false); err != nil {
			return nil, err
		}
		// Loading replays the entire transcript. Do not emit its tail again on
		// the next prompt, or forget background jobs newer than the transcript.
		if before.LastEvent == s.LastEvent {
			s.state = before
		}
		if s.Status == "waiting" {
			if err := a.waiting(ctx, s, history.wait, history.answered); err != nil {
				return nil, err
			}
		}
		if s.state != before {
			if err := s.save(); err != nil {
				return nil, err
			}
		}
	}
	a.loaded.Store(id, true)
	return a.sessionOptions(ctx, s), nil
}

func (a *Agent) ResumeSession(ctx context.Context, req acp.ResumeSessionRequest) (acp.ResumeSessionResponse, error) {
	opts, err := a.restore(ctx, req.SessionId, req.Cwd, false)
	return acp.ResumeSessionResponse{ConfigOptions: opts}, err
}

func (a *Agent) LoadSession(ctx context.Context, req acp.LoadSessionRequest) (acp.LoadSessionResponse, error) {
	opts, err := a.restore(ctx, req.SessionId, req.Cwd, true)
	return acp.LoadSessionResponse{ConfigOptions: opts}, err
}

func notify(ctx context.Context, id acp.SessionId, update acp.SessionUpdate) error {
	peer, ok := acp.AgentSideConnectionFromContext(ctx)
	if !ok {
		return errors.New("missing ACP connection")
	}
	return peer.SessionUpdate(ctx, acp.SessionNotification{SessionId: id, Update: update})
}

// The SDK cancels the matching Prompt context before invoking this callback.
// Prompt owns task.stop so that a late cancellation cannot stop a newer turn.
func (a *Agent) Cancel(context.Context, acp.CancelNotification) error { return nil }
