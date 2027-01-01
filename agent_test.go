package manusacp_test

import (
	"testing"
	"time"

	acp "github.com/caelis-labs/acp-go-sdk"
	adapter "github.com/fanlv/manus-acp"
)

func TestConfigValidation(t *testing.T) {
	for _, cfg := range []adapter.Config{
		{StateDir: "relative"}, {FileLinkRoot: "relative"}, {Profile: "max-missing"},
		{WorkingDirectory: "/work"}, {Worktree: true}, {PollInterval: -time.Second},
	} {
		if _, err := adapter.New(cfg); err == nil {
			t.Errorf("invalid config accepted: %+v", cfg)
		}
	}
}

func TestFileLinkCapability(t *testing.T) {
	const key = "io.github.fanlv.manus-acp/fileLinks"
	for _, root := range []string{"", t.TempDir()} {
		a, err := adapter.New(adapter.Config{StateDir: t.TempDir(), FileLinkRoot: root, AllowFileLinks: true})
		if err != nil {
			t.Fatal(err)
		}
		res, err := a.Initialize(t.Context(), acp.InitializeRequest{})
		if err != nil {
			t.Fatal(err)
		}
		_, staged := res.AgentCapabilities.PromptCapabilities.Meta[key]
		if staged != (root != "") {
			t.Fatalf("incorrect staged attachment capability for %q", root)
		}
	}
}
