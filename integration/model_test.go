package integration_test

import (
	"net/http"
	"sync/atomic"
	"testing"
)

func TestModelSelectionPassthroughAndReset(t *testing.T) {
	var sends atomic.Int32
	cfg := mock(t, func(r *http.Request) string {
		switch r.URL.Path {
		case "/v2/task.create":
			checkBody(t, r, object{
				"agent_profile":    "max-extra",
				"main_model_id":    "opus-5-5",
				"sub_model_id":     "gpt-6-1",
				"interactive_mode": true,
				"async_title":      true,
				"message":          object{"content": []object{{"type": "text", "text": "turn 1"}}},
			})
			return `{"ok":true,"task_id":"model-task"}`
		case "/v2/task.sendMessage":
			switch sends.Add(1) {
			case 1:
				checkBody(t, r, object{
					"task_id":       "model-task",
					"agent_profile": "max-extra",
					"main_model_id": "gemini-4",
					"sub_model_id":  "auto",
					"message":       object{"content": []object{{"type": "text", "text": "turn 2"}}},
				})
			case 2:
				checkBody(t, r, object{
					"task_id":       "model-task",
					"agent_profile": "standard",
					"main_model_id": "auto",
					"message":       object{"content": []object{{"type": "text", "text": "turn 3"}}},
				})
			case 3:
				checkBody(t, r, object{
					"task_id":       "model-task",
					"agent_profile": "standard",
					"message":       object{"content": []object{{"type": "text", "text": "turn 4"}}},
				})
			default:
				t.Errorf("unexpected extra sendMessage")
			}
			return `{"ok":true,"status":"delivered"}`
		case "/v2/task.listMessages":
			switch r.URL.Query().Get("start_event_id") {
			case "":
				return `{"ok":true,"messages":[{"id":"a1","type":"assistant_message","assistant_message":{"content":"ok 1"}},{"id":"s1","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			case "s1":
				return `{"ok":true,"messages":[{"id":"u2","type":"user_message","user_message":{"content":"turn 2"}},{"id":"a2","type":"assistant_message","assistant_message":{"content":"ok 2"}},{"id":"s2","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			case "s2":
				return `{"ok":true,"messages":[{"id":"u3","type":"user_message","user_message":{"content":"turn 3"}},{"id":"a3","type":"assistant_message","assistant_message":{"content":"ok 3"}},{"id":"s3","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			case "s3":
				return `{"ok":true,"messages":[{"id":"u4","type":"user_message","user_message":{"content":"turn 4"}},{"id":"a4","type":"assistant_message","assistant_message":{"content":"ok 4"}},{"id":"s4","type":"status_update","status_update":{"agent_status":"stopped"}}]}`
			}
		case "/v2/task.detail":
			return `{"ok":true,"task":{"status":"stopped"}}`
		}
		return unexpected(t, r)
	})
	cfg.Profile = "max-extra"
	p := connect(t, cfg)
	p.start()

	req1 := p.prompt("turn 1")
	req1["_meta"] = object{taskMeta: object{"mainModelId": "opus-5-5", "subModelId": "gpt-6-1"}}
	p.call("session/prompt", req1)

	req2 := p.prompt("turn 2")
	req2["_meta"] = object{taskMeta: object{"mainModelId": "gemini-4"}}
	p.call("session/prompt", req2)

	p.call("session/set_config_option", object{"sessionId": p.id, "configId": "model", "value": "standard"})
	p.turn("turn 3")
	p.turn("turn 4")

	if sends.Load() != 3 {
		t.Fatalf("got %d follow-up sends, want 3", sends.Load())
	}
}
