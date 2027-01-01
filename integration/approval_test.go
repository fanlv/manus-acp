package integration_test

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestExplicitConfirmation(t *testing.T) {
	const wait = `{"id":"wait","type":"status_update","status_update":{"agent_status":"waiting","status_detail":{"waiting_for_event_type":"terminalExecute","waiting_for_event_id":"target"}}}`
	var confirmed, pollsAfterConfirm atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"task3"}`
		case "/v2/task.listMessages":
			switch r.URL.Query().Get("start_event_id") {
			case "target":
				return `{"ok":true,"messages":[{"id":"target","type":"tool_used","tool_used":{"tool":"terminal","params":{"command":"pwd","cwd":"/work"}}}]}`
			case "wait":
				if pollsAfterConfirm.Add(1) <= 2 {
					return `{"ok":true,"messages":[` + wait + `]}`
				}
				return `{"ok":true,"messages":[` + wait + `,
					{"id":"answer","type":"assistant_message","assistant_message":{"content":"command completed"}},
					{"id":"end","type":"status_update","status_update":{"agent_status":"stopped"}}
				]}`
			default:
				return `{"ok":true,"messages":[` + wait + `]}`
			}
		case "/v2/task.confirmAction":
			confirmed.Add(1)
			data, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(data), `"event_id":"target"`) || !strings.Contains(string(data), `"input":{"accept":true}`) {
				t.Errorf("confirm: %s", data)
			}
			return `{"ok":true,"confirmed":true}`
		case "/v2/task.detail":
			if pollsAfterConfirm.Load() <= 2 {
				return `{"ok":true,"task":{"status":"waiting"}}`
			}
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	out := p.turn("test command")
	if !strings.Contains(out, "pwd") || !strings.Contains(out, "/manus approve target") || confirmed.Load() != 0 {
		t.Fatalf("terminal review: %s", out)
	}
	p.send("session/prompt", p.prompt("/manus approve wrong"))
	if res, _ := p.read(); res["error"] == nil || confirmed.Load() != 0 {
		t.Fatalf("accepted wrong event: %v", res)
	}
	if out := p.turn("/manus approve target"); confirmed.Load() != 1 || !strings.Contains(out, "command completed") {
		t.Fatalf("approval did not finish the command: %s", out)
	}
	p.send("session/prompt", p.prompt("/manus approve target"))
	if res, _ := p.read(); res["error"] == nil || confirmed.Load() != 1 {
		t.Fatalf("repeated approval: %v", res)
	}
}

func TestManualApprovalAfterExternalChange(t *testing.T) {
	var confirms atomic.Int32
	p := connect(t, mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"stale"}`
		case "/v2/task.listMessages":
			switch r.URL.Query().Get("start_event_id") {
			case "":
				return `{"ok":true,"messages":[{"id":"hold","type":"status_update","status_update":{"agent_status":"waiting","status_detail":{"waiting_for_event_type":"terminalExecute","waiting_for_event_id":"cmd"}}}]}`
			case "cmd":
				return `{"ok":true,"messages":[{"id":"cmd","type":"tool_used","tool_used":{"tool":"terminal","params":{"command":"pwd"}}}]}`
			case "hold":
				return `{"ok":true,"messages":[{"id":"answer","type":"assistant_message","assistant_message":{"content":"handled elsewhere"}},{"id":"end","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			}
		case "/v2/task.confirmAction":
			confirms.Add(1)
			return `{"ok":true,"confirmed":true}`
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	}))
	p.start()
	if out := p.turn("check"); !strings.Contains(out, "/manus approve cmd") {
		t.Fatalf("missing review: %s", out)
	}
	p.send("session/prompt", p.prompt("/manus approve cmd"))
	if res, _ := p.read(); !strings.Contains(asJSON(res["error"]), "/manus sync") || confirms.Load() != 0 {
		t.Fatalf("stale approval sent %d times: %v", confirms.Load(), res)
	}
	if out := p.turn("/manus sync"); strings.Count(out, "handled elsewhere") != 1 {
		t.Fatalf("lost progress: %s", out)
	}
}

func TestUnknownActionAndTaskError(t *testing.T) {
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"task5"}`
		case "/v2/task.listMessages":
			if r.URL.Query().Get("start_event_id") == "hold" {
				return `{"ok":true,"messages":[{"id":"bad","type":"error_message","error_message":{"content":"execution failed"}},{"id":"end","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			}
			return `{"ok":true,"messages":[{"id":"hold","type":"status_update","status_update":{"agent_status":"waiting","status_detail":{"waiting_for_event_type":"otherAction","waiting_for_event_id":"other"}}}]}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	if out := p.turn("review"); !strings.Contains(out, "manus.im/app/task5") || strings.Contains(out, "/manus approve") {
		t.Fatalf("unsafe fallback: %s", out)
	}
	p.send("session/prompt", p.prompt("/manus approve other"))
	if res, _ := p.read(); res["error"] == nil {
		t.Fatal("approved unknown action")
	}
	p.send("session/prompt", p.prompt("/manus sync"))
	if res, _ := p.read(); !strings.Contains(asJSON(res["error"]), "execution failed") {
		t.Fatalf("missing task failure: %v", res)
	}
}

func TestInteractiveApproval(t *testing.T) {
	for _, tc := range []struct {
		kind, action string
		input        object
	}{
		{"terminalExecute", "accept", object{"accept": true}},
		{"apiHighCreditNotice", "accept", object{"action": "accept"}},
		{"apiHighCreditNotice", "reject", object{"action": "reject"}},
	} {
		t.Run(tc.kind+"/"+tc.action, func(t *testing.T) {
			testConfirmation(t, tc.kind, tc.action, tc.input)
		})
	}
}

func testConfirmation(t *testing.T, kind, action string, input object) {
	t.Helper()
	var approved atomic.Bool
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			return `{"ok":true,"task_id":"interactive"}`
		case "/v2/task.listMessages":
			const command = `{"id":"cmd","type":"tool_used","tool_used":{"tool":"terminal","status":"pending_confirmation","params":{"command":"pwd","cwd":"/work"}}}`
			switch r.URL.Query().Get("start_event_id") {
			case "":
				return `{"ok":true,"messages":[` + command + `,{"id":"hold","type":"status_update","status_update":{"agent_status":"waiting","status_detail":{"waiting_for_event_type":"` + kind + `","waiting_for_event_id":"cmd","waiting_description":"Review this command"}}}]}`
			case "cmd":
				return `{"ok":true,"messages":[` + command + `]}`
			case "hold":
				if !approved.Load() {
					return `{"ok":true,"messages":[]}`
				}
				return `{"ok":true,"messages":[{"id":"done","type":"tool_used","tool_used":{"tool":"terminal","status":"success"}},{"id":"end","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			}
		case "/v2/task.confirmAction":
			checkBody(t, r, object{"task_id": "interactive", "event_id": "cmd", "input": input})
			if r.Method != "POST" || approved.Swap(true) {
				t.Error("unexpected approval")
			}
			return `{"ok":true,"confirmed":true}`
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	var cards int
	p.confirm = func(card object) object {
		cards++
		if card["kind"] != kind || card["command"] != "pwd" || card["directory"] != "/work" || card["description"] != "Review this command" {
			t.Fatalf("invalid review: %v", card)
		}
		return object{"action": action}
	}
	req := p.prompt("check")
	req["_meta"] = object{taskMeta: object{"interactive": true}}
	res, out := p.call("session/prompt", req)
	if cards != 1 || !approved.Load() || res["stopReason"] != "end_turn" || strings.Count(out, `"sessionUpdate":"tool_call"`) != 1 {
		t.Fatalf("approval: cards=%d, result=%v, updates=%s", cards, res, out)
	}
}

func TestInteractiveQuestion(t *testing.T) {
	var answered atomic.Bool
	cfg := mock(t, func(r *http.Request) string {
		switch r.Method + " " + r.URL.Path {
		case "POST /v2/task.create":
			return `{"ok":true,"task_id":"ask"}`
		case "GET /v2/task.listMessages":
			switch r.URL.Query().Get("start_event_id") {
			case "":
				return `{"ok":true,"messages":[
					{"id":"q","type":"assistant_message","assistant_message":{"content":"Formats?","question_expectation":{"options":["PDF","CSV"],"selection_mode":"multiple","response_method":"send_message"}}},
					{"id":"hold","type":"status_update","status_update":{"agent_status":"waiting","status_detail":{"waiting_for_event_type":"messageAskUser","waiting_for_event_id":"q"}}}]}`
			case "hold":
				if !answered.Load() {
					return `{"ok":true,"messages":[]}`
				}
				return `{"ok":true,"messages":[{"id":"answer","type":"user_message","user_message":{"content":"PDF, CSV"}},{"id":"end","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			}
		case "POST /v2/task.sendMessage":
			checkBody(t, r, object{"task_id": "ask", "agent_profile": "standard", "message": object{"content": []object{{"type": "text", "text": "PDF, CSV"}}}})
			if answered.Swap(true) {
				t.Error("sent the same answer twice")
			}
			return `{"ok":true,"status":"delivered"}`
		case "GET /v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	})
	p := connect(t, cfg)
	p.start()
	p.confirm = func(card object) object {
		if card["kind"] != "question" || card["description"] != "Formats?" || card["multiple"] != true || asJSON(card["options"]) != `["PDF","CSV"]` {
			t.Fatalf("unexpected choices: %v", card)
		}
		return object{"action": "answer", "text": "PDF, CSV"}
	}
	req := p.prompt("export")
	req["_meta"] = object{taskMeta: object{"interactive": true}}
	p.call("session/prompt", req)
	if !answered.Load() {
		t.Fatal("missing answer")
	}
}
