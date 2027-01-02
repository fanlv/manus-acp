// Package manusacp exposes Manus API v2 tasks as an ACP agent.
package manusacp

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"sync"
	"time"

	"github.com/eino-contrib/acp"
	"github.com/eino-contrib/acp/conn"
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
	MainModelID      string
	SubModelID       string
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
	acp.BaseAgent
	api             *manus.Client
	sessions        *session.Store
	turns           turn.Runner
	discoverDevices bool
	devices         deviceCache
	prompts         sync.Map // acp.SessionID -> context.CancelFunc
}

var (
	_ acp.Agent            = (*Agent)(nil)
	_ acp.ExtMethodHandler = (*Agent)(nil)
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
	mainModelID, err := turn.ValidateModelID(cfg.MainModelID)
	if err != nil {
		return nil, err
	}
	subModelID, err := turn.ValidateModelID(cfg.SubModelID)
	if err != nil {
		return nil, err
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
			API:                client,
			PollInterval:       cfg.PollInterval,
			DefaultMainModelID: mainModelID,
			DefaultSubModelID:  subModelID,
			Files:              content.Files{AllowFileLinks: cfg.AllowFileLinks, FileLinkRoot: cfg.FileLinkRoot},
		},
	}, nil
}

// SetClientConnection binds callbacks for one connection before it starts.
func (a *Agent) SetClientConnection(client *conn.AgentConnection) {
	a.sessions.Client = client
}

func (a *Agent) Initialize(context.Context, acp.InitializeRequest) (acp.InitializeResponse, error) {
	prompt := acp.PromptCapabilities{Image: true, Audio: true, EmbeddedContext: true,
		Meta: map[string]any{
			turn.TaskExtension:           true,
			turn.ModelSelectionExtension: true,
		}}
	if a.turns.Files.FileLinkRoot != "" {
		// Only the launcher can grant access to staged attachments outside cwd.
		prompt.Meta["io.github.fanlv.manus-acp/fileLinks"] = true
	}
	return acp.InitializeResponse{
		ProtocolVersion: acp.ProtocolVersion(acp.CurrentProtocolVersion),
		AgentInfo:       &acp.Implementation{Name: "manus-acp", Title: "Manus", Version: Version},
		AuthMethods:     []acp.AuthMethod{},
		AgentCapabilities: &acp.AgentCapabilities{
			LoadSession:         true,
			SessionCapabilities: &acp.SessionCapabilities{Resume: &acp.SessionResumeCapabilities{}},
			PromptCapabilities:  &prompt,
		},
	}, nil
}

// A model probe must never create a paid Manus task.
func (a *Agent) NewSession(ctx context.Context, req acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	if err := checkMCPServers(req.MCPServers); err != nil {
		return acp.NewSessionResponse{}, err
	}
	s, err := a.sessions.Create(req.Cwd)
	if err != nil {
		return acp.NewSessionResponse{}, err
	}
	return acp.NewSessionResponse{SessionID: s.ID, ConfigOptions: a.sessionOptions(ctx, s)}, nil
}

func (a *Agent) ResumeSession(ctx context.Context, req acp.ResumeSessionRequest) (acp.ResumeSessionResponse, error) {
	if err := checkMCPServers(req.MCPServers); err != nil {
		return acp.ResumeSessionResponse{}, err
	}
	s, err := a.sessions.Restore(req.SessionID, req.Cwd, nil)
	if err != nil {
		return acp.ResumeSessionResponse{}, err
	}
	return acp.ResumeSessionResponse{ConfigOptions: a.sessionOptions(ctx, s)}, nil
}

func (a *Agent) LoadSession(ctx context.Context, req acp.LoadSessionRequest) (acp.LoadSessionResponse, error) {
	if err := checkMCPServers(req.MCPServers); err != nil {
		return acp.LoadSessionResponse{}, err
	}
	s, err := a.sessions.Restore(req.SessionID, req.Cwd, func(s *session.Session) error {
		return a.turns.Replay(ctx, s)
	})
	if err != nil {
		return acp.LoadSessionResponse{}, err
	}
	return acp.LoadSessionResponse{ConfigOptions: a.sessionOptions(ctx, s)}, nil
}

func checkMCPServers(servers []acp.MCPServer) error {
	if len(servers) != 0 {
		return acp.ErrInvalidParams("mcpServers must be empty for Manus tasks")
	}
	return nil
}

func (a *Agent) Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	if !a.api.Authenticated() {
		return acp.PromptResponse{}, acp.NewRPCError(int(acp.ErrorCodeAuthenticationRequired), "set MANUS_API_KEY and restart manus-acp", nil)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if _, busy := a.prompts.LoadOrStore(req.SessionID, cancel); busy {
		return acp.PromptResponse{}, acp.ErrInvalidParams("session already in use")
	}
	defer a.prompts.Delete(req.SessionID)
	s, err := a.sessions.Open(req.SessionID)
	if err != nil {
		return acp.PromptResponse{}, err
	}
	defer s.Close()
	return a.turns.Prompt(ctx, s, req)
}

// Prompt owns task.stop while it still holds the session lock.
func (a *Agent) SessionCancel(_ context.Context, req acp.CancelNotification) error {
	if cancel, ok := a.prompts.Load(req.SessionID); ok {
		cancel.(context.CancelFunc)()
	}
	return nil
}

func (a *Agent) HandleExtMethod(ctx context.Context, method string, _ json.RawMessage) (any, error) {
	if method != "_manus/projects" {
		return nil, acp.ErrMethodNotFound(method)
	}
	if !a.api.Authenticated() {
		return nil, acp.NewRPCError(int(acp.ErrorCodeAuthenticationRequired), "configure the Manus API key first", nil)
	}
	projects, err := a.api.Projects(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"projects": projects}, nil
}
