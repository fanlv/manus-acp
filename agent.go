// Package manusacp exposes Manus API v2 tasks as an ACP agent.
package manusacp

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/content"
	"github.com/fanlv/manus-acp/internal/manus"
	"github.com/fanlv/manus-acp/internal/session"
	"github.com/fanlv/manus-acp/internal/turn"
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

// Agent serves one ACP connection. Sessions share its API client and device cache.
type Agent struct {
	api             *manus.Client
	sessions        *session.Store
	turns           turn.Runner
	discoverDevices bool
	devices         deviceCache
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
	if cfg.DeviceID == "" && (cfg.Worktree || cfg.WorkingDirectory != "") {
		return nil, errors.New("working-directory and worktree require a device ID")
	}
	if cfg.PollInterval == 0 {
		cfg.PollInterval = 2 * time.Second
	}
	if cfg.PollInterval < 0 {
		return nil, errors.New("poll interval must be positive")
	}
	if cfg.FileLinkRoot != "" && !filepath.IsAbs(cfg.FileLinkRoot) {
		return nil, errors.New("file link root must be an absolute path")
	}
	target := session.Target{
		API:       client.BaseURL(),
		ProjectID: cfg.ProjectID,
		Device: manus.Environment{
			DeviceID:  cfg.DeviceID,
			Directory: cfg.WorkingDirectory,
			Worktree:  cfg.Worktree,
		},
	}
	sessions, err := session.NewStore(cfg.StateDir, target, cfg.Profile)
	if err != nil {
		return nil, err
	}
	return &Agent{
		api:             client,
		sessions:        sessions,
		discoverDevices: cfg.DiscoverDevices,
		turns: turn.Runner{
			API:          client,
			PollInterval: cfg.PollInterval,
			Files:        content.Files{AllowFileLinks: cfg.AllowFileLinks, FileLinkRoot: cfg.FileLinkRoot},
		},
	}, nil
}

func (a *Agent) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	prompt := acp.PromptCapabilities{Image: true, Audio: true, EmbeddedContext: true,
		Meta: map[string]json.RawMessage{turn.TaskExtension: json.RawMessage("true")}}
	if a.turns.Files.FileLinkRoot != "" {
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
	if err := checkMCPServers(req.McpServers); err != nil {
		return acp.NewSessionResponse{}, err
	}
	s, err := a.sessions.Create(req.Cwd)
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	return acp.NewSessionResponse{SessionId: s.ID, ConfigOptions: a.sessionOptions(ctx, s)}, nil
}

func (a *Agent) ResumeSession(ctx context.Context, req acp.ResumeSessionRequest) (acp.ResumeSessionResponse, error) {
	if err := checkMCPServers(req.McpServers); err != nil {
		return acp.ResumeSessionResponse{}, err
	}
	s, err := a.sessions.Restore(req.SessionId, req.Cwd, nil)
	if err != nil {
		return acp.ResumeSessionResponse{}, err
	}
	return acp.ResumeSessionResponse{ConfigOptions: a.sessionOptions(ctx, s)}, nil
}

func (a *Agent) LoadSession(ctx context.Context, req acp.LoadSessionRequest) (acp.LoadSessionResponse, error) {
	if err := checkMCPServers(req.McpServers); err != nil {
		return acp.LoadSessionResponse{}, err
	}
	s, err := a.sessions.Restore(req.SessionId, req.Cwd, func(s *session.Session) error {
		return a.turns.Replay(ctx, s)
	})
	if err != nil {
		return acp.LoadSessionResponse{}, err
	}
	return acp.LoadSessionResponse{ConfigOptions: a.sessionOptions(ctx, s)}, nil
}

func checkMCPServers(servers []acp.McpServer) error {
	if len(servers) != 0 {
		return acp.NewInvalidParams("mcpServers must be empty for Manus tasks")
	}
	return nil
}

func (a *Agent) Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	if !a.api.Authenticated() {
		return acp.PromptResponse{}, acp.NewAuthRequired("set MANUS_API_KEY and restart manus-acp")
	}
	s, err := a.sessions.Open(req.SessionId)
	if err != nil {
		return acp.PromptResponse{}, err
	}
	defer s.Close()
	return a.turns.Prompt(ctx, s, req)
}

// The SDK cancels the matching Prompt context before invoking this callback.
// Prompt owns task.stop so that a late cancellation cannot stop a newer turn.
func (a *Agent) Cancel(context.Context, acp.CancelNotification) error { return nil }

func (a *Agent) HandleExtensionMethod(ctx context.Context, method string, _ json.RawMessage) (any, error) {
	if method != "_manus/projects" {
		return nil, acp.NewMethodNotFound(method)
	}
	if !a.api.Authenticated() {
		return nil, acp.NewAuthRequired("configure the Manus API key first")
	}
	projects, err := a.api.Projects(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"projects": projects}, nil
}
