package manusacp_test

import (
	"testing"
	"time"

	"github.com/eino-contrib/acp"
	adapter "github.com/fanlv/manus-acp"
)

func TestConfigValidation(t *testing.T) {
	for _, cfg := range []adapter.Config{
		{StateDir: "relative"}, {FileLinkRoot: "relative"}, {Profile: "max-missing"},
		{WorkingDirectory: "/work"}, {Worktree: true}, {PollInterval: -time.Second},
		{MainModelID: "bad\nmodel"}, {SubModelID: string(make([]byte, 129))},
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
		if res.AgentCapabilities.PromptCapabilities.Meta["io.github.fanlv.manus-acp/modelSelection"] != true {
			t.Fatal("missing modelSelection capability")
		}
	}
}
