package integration_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	adapter "github.com/fanlv/manus-acp"
)

func TestClientMCPServersAreRejected(t *testing.T) {
	p := connect(t, mock(t, func(r *http.Request) string { return unexpected(t, r) }))
	servers := []object{{"name": "example", "command": filepath.Join(p.cwd, "example-mcp"), "args": []string{}, "env": []any{}}}
	for _, method := range []string{"session/new", "session/load", "session/resume"} {
		params := object{"cwd": p.cwd, "mcpServers": servers}
		if method != "session/new" {
			params["sessionId"] = p.id
		}
		p.send(method, params)
		res, _ := p.read()
		err, _ := res["error"].(object)
		if err["code"] != float64(-32602) || !strings.Contains(asJSON(err), "mcpServers must be empty") {
			t.Fatalf("%s: expected an explicit MCP configuration error, got %v", method, res)
		}
		if method == "session/new" {
			entries, err := os.ReadDir(p.cwd)
			if err != nil || len(entries) != 0 {
				t.Fatalf("rejected request created session files: %v (%v)", entries, err)
			}
			p.start()
		}
	}
	p.call("session/resume", object{"cwd": p.cwd, "sessionId": p.id, "mcpServers": []any{}})
}

func TestNoKeyProbe(t *testing.T) {
	p := connect(t, adapter.Config{StateDir: t.TempDir()})
	p.start()
	p.send("session/prompt", p.prompt("requires a key"))
	res, _ := p.read()
	if !strings.Contains(asJSON(res["error"]), "MANUS_API_KEY") {
		t.Fatalf("missing auth guidance: %v", res)
	}
}

func TestDeviceSelectionAndProjectBinding(t *testing.T) {
	var lookups, creates atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/project.list":
			return `{"ok":true,"data":[{"id":"chosen","name":"Test"}]}`
		case "/v2/device.list":
			lookups.Add(1)
			return `{"ok":true,"data":[{"device_id":"cloud","kind":"cloud_computer","state":"online"},{"device_id":"mac","kind":"desktop","state":"online","folders":[{"path":"/work"}]},{"device_id":"hidden","kind":"desktop","state":"offline","folders":[{"path":"/offline"}]}]}`
		case "/v2/task.create":
			creates.Add(1)
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"project_id":"chosen"`) || !strings.Contains(string(body), `"device_id":"cloud"`) {
				t.Errorf("wrong target: %s", body)
			}
			return `{"ok":true,"task_id":"bound"}`
		case "/v2/task.listMessages":
			return `{"ok":true,"messages":[{"id":"end","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	})
	cfg.DiscoverDevices = true
	cfg.ProjectID = "default"
	p := connect(t, cfg)
	projects, _ := p.call("_manus/projects", object{})
	if !strings.Contains(asJSON(projects), `"id":"chosen"`) {
		t.Fatal(projects)
	}
	p.start()
	pick := func(id string) object { return object{"sessionId": p.id, "configId": "execution_device", "value": id} }
	res, _ := p.call("session/set_config_option", pick("cloud"))
	options := asJSON(res)
	if !strings.Contains(options, `"currentValue":"cloud"`) || !strings.Contains(options, "/work") || strings.Contains(options, "/offline") || lookups.Load() != 1 {
		t.Fatalf("invalid or uncached choices: %s, lookups=%d", options, lookups.Load())
	}
	req := p.prompt("start")
	req["_meta"] = object{taskMeta: object{"projectId": "chosen"}}
	p.call("session/prompt", req)
	p.send("session/set_config_option", pick("sandbox"))
	if res, _ := p.read(); res["error"] == nil {
		t.Fatal("changed device after task creation")
	}
	req["_meta"] = object{taskMeta: object{"projectId": "default"}}
	p.send("session/prompt", req)
	if res, _ := p.read(); res["error"] == nil || lookups.Load() != 2 || creates.Load() != 1 {
		t.Fatalf("project or device binding failed: %v lookups=%d creates=%d", res, lookups.Load(), creates.Load())
	}
}
