package integration_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const taskMeta = "io.github.fanlv.manus-acp/task"

func (p *peer) structuredPrompt(text string) object {
	req := p.prompt(text)
	req["_meta"] = object{taskMeta: object{"outputs": []string{"report"}}}
	return req
}

func TestSyncRecoversStructuredOutputAfterDetailFailure(t *testing.T) {
	const output = `{"id":"out","type":"structured_output_result","structured_output_result":{"success":true,"value":{"report":"private answer"}}}`
	var creates, details, polls atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			creates.Add(1)
			return `{"ok":true,"task_id":"recovery"}`
		case "/v2/task.listMessages":
			switch r.URL.Query().Get("start_event_id") {
			case "":
				return `{"ok":true,"messages":[` + output + `,{"id":"end","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			case "out":
				return `{"ok":true,"messages":[` + output + `]}`
			case "end":
				if polls.Add(1) > 3 {
					return `{"ok":false,"error":{"message":"result missed"}}`
				}
				return `{"ok":true,"messages":[]}`
			}
		case "/v2/task.detail":
			if details.Add(1) == 1 {
				return `{"ok":false,"error":{"message":"interrupted"}}`
			}
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	p.send("session/prompt", p.structuredPrompt("run"))
	if res, _ := p.read(); !strings.Contains(asJSON(res["error"]), "interrupted") {
		t.Fatalf("expected a detail error: %v", res)
	}
	p.Close()
	data, err := os.ReadFile(filepath.Join(cfg.StateDir, p.id+".json"))
	if err != nil || strings.Contains(string(data), "private answer") {
		t.Fatalf("unsafe or missing state: %v", err)
	}
	other := connect(t, cfg)
	other.id = p.id
	other.call("session/resume", object{"sessionId": p.id, "cwd": p.cwd, "mcpServers": []any{}})
	res, _ := other.call("session/prompt", other.structuredPrompt("/manus sync"))
	if creates.Load() != 1 || !strings.Contains(asJSON(res["_meta"]), `"report":"private answer"`) {
		t.Fatalf("recovery failed: %v (created %d)", res, creates.Load())
	}
}
