package integration_test

import (
	"bytes"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	adapter "github.com/fanlv/manus-acp"
)

// Replay the wire types observed on v2, including the inclusive event cursor,
// a late suggestion and optional credit_usage. No real account is needed.
func TestBinaryE2E(t *testing.T) {
	const end = `{"id":"end","type":"status_update","timestamp":"1767225600000","status_update":{"agent_status":"stopped"}}`
	const hint = `{"id":"hint","type":"tool_used","timestamp":"1767225602000","tool_used":{"tool":"suggestion","status":"success"}}`
	var created, sent, uploaded atomic.Bool
	upload := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil || string(data) != "Q7PLUM\n" || r.Method != "PUT" || r.Header.Get("x-manus-api-key") != "" || uploaded.Swap(true) {
			t.Error("invalid presigned upload")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upload.Close()
	cfg := mock(t, func(r *http.Request) string {
		q := r.URL.Query()
		switch r.Method + " " + r.URL.Path {
		case "GET /v2/device.list", "GET /v2/project.list":
			return `{"ok":true,"data":[]}`
		case "POST /v2/file.upload":
			checkBody(t, r, object{"filename": "probe.txt"})
			return `{"ok":true,"file":{"id":"upload","status":"pending"},"upload_url":"` + upload.URL + `/put"}`
		case "GET /v2/file.detail":
			if !uploaded.Load() || q.Get("file_id") != "upload" {
				t.Error("file was not uploaded")
			}
			return `{"ok":true,"file":{"id":"upload","status":"uploaded","bytes":"7","error_message":null}}`
		case "POST /v2/task.create":
			if created.Swap(true) {
				t.Error("duplicate task")
			}
			checkBody(t, r, object{
				"agent_profile": "lite", "interactive_mode": true, "async_title": true,
				"message":                  object{"content": []object{{"type": "text", "text": startPrompt}, {"type": "file", "file_id": "upload", "filename": "probe.txt"}}},
				"structured_output_schema": object{"type": "object", "properties": object{"report": object{"type": "string"}}, "required": []string{"report"}, "additionalProperties": false},
			})
			return `{"ok":true,"task_id":"probe"}`
		case "POST /v2/task.sendMessage":
			if sent.Swap(true) {
				t.Error("duplicate follow-up")
			}
			checkBody(t, r, object{"task_id": "probe", "agent_profile": "lite", "message": object{"content": []object{{"type": "text", "text": followupPrompt}}}})
			return `{"ok":true,"task_id":"probe","status":"delivered"}`
		case "GET /v2/task.listMessages":
			if q.Get("task_id") != "probe" || q.Get("order") != "asc" || q.Get("verbose") != "true" || q.Get("limit") != "100" {
				t.Error("unexpected event query", q)
			}
			switch q.Get("start_event_id") {
			case "":
				return `{"ok":true,"messages":[
					{"id":"u","type":"user_message","timestamp":"1767225599000","user_message":{"content":"read"}},
					{"id":"a","type":"assistant_message","timestamp":"1767225599998","assistant_message":{"content":"Q7PLUM"}},
					{"id":"out","type":"structured_output_result","timestamp":"1767225599999","structured_output_result":{"success":true,"value":{"report":"Q7PLUM"},"error":null}},` + end + `]}`
			case "end":
				return `{"ok":true,"messages":[` + end + `,
					{"id":"u2","type":"user_message","timestamp":1767225600020},
					{"id":"a2","type":"assistant_message","timestamp":"1767225600999","assistant_message":{
						"content":"ACK-E2E [download](/work/receipt.txt)",
						"attachments":[{"filename":"receipt.txt","content_type":"text/plain","path":"/work/receipt.txt","url":"https://example.org/receipt.txt"}]}},
					{"id":"end2","type":"status_update","timestamp":"1767225601000","status_update":{"agent_status":"stopped"}},` + hint + `]}`
			case "hint":
				return `{"ok":true,"messages":[` + hint + `]}`
			}
		case "GET /v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped","updated_at":"1767225602","last_activity_at":"1767225601"}}`
		}
		return unexpected(t, r)
	})
	runBinaryConversation(t, cfg, 10*time.Second)
	if !created.Load() || !sent.Load() {
		t.Error("missing task or follow-up")
	}
}

const startPrompt = "Read the only line of the attached file. Reply with exactly that marker, and return the marker alone as report. No external actions or connectors."
const followupPrompt = "In this sandbox create a plain text file named receipt.txt containing only ACK-E2E. Attach the file to your answer and reply ACK-E2E. No external actions or connectors."

func TestLiveManusE2E(t *testing.T) {
	if os.Getenv("MANUS_ACP_LIVE_TEST") != "1" {
		t.Skip("set MANUS_ACP_LIVE_TEST=1 to create a billable sandbox task")
	}
	key := os.Getenv("MANUS_API_KEY")
	if strings.TrimSpace(key) == "" {
		t.Fatal("MANUS_API_KEY is required")
	}
	runBinaryConversation(t, adapter.Config{APIKey: key, StateDir: t.TempDir(), PollInterval: 2 * time.Second}, 3*time.Minute)
}

// Use a new process for resume so the only connection between turns is the
// session file. Explicitly clear inherited project, device and key-file options.
func runBinaryConversation(t *testing.T, cfg adapter.Config, timeout time.Duration) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "manus-acp.exe")
	if data, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, "../cmd/manus-acp").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, data)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "probe.txt")
	if err := os.WriteFile(file, []byte("Q7PLUM\n"), 0600); err != nil {
		t.Fatal(err)
	}
	open := func() *peer {
		cmd := exec.CommandContext(t.Context(), bin, "--state-dir", cfg.StateDir, "--file-link-root", dir,
			"--profile", "lite", "--poll-interval", cfg.PollInterval.String(), "--project-id=", "--device-id=", "--working-directory=", "--api-key-file=")
		cmd.Env = append(os.Environ(), "MANUS_API_KEY="+cfg.APIKey, "MANUS_API_BASE_URL="+cfg.BaseURL)
		wire, client := net.Pipe()
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		cmd.Stdin, cmd.Stdout = wire, wire
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			client.Close()
			wire.Close()
			cmd.Wait()
			log := stderr.String()
			if strings.Contains(log, startPrompt) || strings.Contains(log, "Q7PLUM") || strings.Contains(log, "ACK-E2E") {
				t.Error("ACP message content leaked to stderr")
			}
		})
		return initialize(t, client, dir, timeout)
	}
	p := open()
	p.call("_manus/projects", object{})
	p.start()
	req := p.structuredPrompt(startPrompt)
	uri := (&url.URL{Scheme: "file", Path: filepath.ToSlash(file)}).String()
	req["prompt"] = append(req["prompt"].([]object), object{"type": "resource_link", "name": "probe.txt", "uri": uri, "mimeType": "text/plain", "size": 7})
	res, out := p.call("session/prompt", req)
	if res["stopReason"] != "end_turn" || !strings.Contains(out, "Q7PLUM") || !strings.Contains(asJSON(res["_meta"]), `"report":"Q7PLUM"`) {
		t.Fatal("missing file marker in assistant response or structured output")
	}
	p.Close()
	next := open()
	next.id = p.id
	next.call("session/resume", object{"sessionId": p.id, "cwd": dir, "mcpServers": []any{}})
	out = next.turn(followupPrompt)
	if !strings.Contains(out, "ACK-E2E") || strings.Contains(out, "Q7PLUM") {
		t.Fatal("missing follow-up or repeated first response")
	}
	if !strings.Contains(out, `"type":"resource_link"`) || !strings.Contains(out, "receipt.txt") {
		t.Fatal("missing output attachment")
	}
	if out := next.turn("/manus sync"); strings.Contains(out, "ACK-E2E") || strings.Contains(out, "Q7PLUM") || strings.Contains(out, "receipt.txt") {
		t.Fatal("duplicate response on sync")
	}
}
