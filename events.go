package manusacp

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
)

func first(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

var markdownLink = regexp.MustCompile(`!?\[([^\]\n]*)\]\((<[^>\n]+>|[^)\n]+)\)`)

// A sandbox path has no meaning on the client. Send each downloadable
// attachment once as a standard content block, including on session/load.
func emitMessage(ctx context.Context, id acp.SessionId, msg manus.EventMessage, user bool) error {
	text := msg.Content
	if len(msg.Question.Options) > 0 {
		text += "\n\n- " + strings.Join(msg.Question.Options, "\n- ")
	}
	var links []acp.ContentBlock
	seen := make(map[string]bool)
	for _, file := range msg.Attachments {
		name := file.Filename
		if name == "" && file.Path != "" {
			name = path.Base(file.Path)
		}
		name = first(name, "attachment")
		u, err := url.Parse(file.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			text += "\n\n" + name
			continue
		}
		// Keep the author's link label, without the temporary URL or the
		// sandbox-only destination. Sophia will provide a durable link.
		text = markdownLink.ReplaceAllStringFunc(text, func(link string) string {
			parts := markdownLink.FindStringSubmatch(link)
			dest := strings.Trim(parts[2], "<>")
			if dest == file.Path || dest == file.URL {
				return parts[1]
			}
			return link
		})
		text = strings.ReplaceAll(text, file.URL, name)
		if seen[file.URL] {
			continue
		}
		seen[file.URL] = true
		block := acp.ResourceLinkBlock(name, u.String())
		if file.ContentType != "" {
			block.ResourceLink.MimeType = &file.ContentType
		}
		links = append(links, block)
	}
	emit := acp.UpdateAgentMessage
	if user {
		emit = acp.UpdateUserMessage
	}
	if text = strings.Trim(text, "\n"); text != "" {
		if !user {
			text += "\n\n"
		}
		if err := notify(ctx, id, emit(acp.TextBlock(text))); err != nil {
			return err
		}
	}
	for _, block := range links {
		if err := notify(ctx, id, emit(block)); err != nil {
			return err
		}
	}
	return nil
}

func emitEvent(ctx context.Context, id acp.SessionId, e manus.Event, replay bool) error {
	var update acp.SessionUpdate
	switch e.Type {
	case "user_message":
		if !replay {
			return nil
		}
		return emitMessage(ctx, id, e.User, true)
	case "assistant_message":
		return emitMessage(ctx, id, e.Assistant, false)
	case "tool_used":
		t := e.Tool
		// Manus can append follow-up suggestions after "stopped", even
		// after the next poll starts. Advance the cursor without showing
		// these UI hints as work performed during the next turn.
		if t.Tool == "suggestion" && t.Status == "success" {
			return nil
		}
		status := acp.ToolCallStatusInProgress
		switch t.Status {
		case "success":
			status = acp.ToolCallStatusCompleted
		case "error", "rollback":
			status = acp.ToolCallStatusFailed
		case "pending_confirmation":
			status = acp.ToolCallStatusPending
		}
		title := first(t.Brief, t.Description, t.Message.Action, t.Tool, "Manus")
		opts := []acp.ToolCallStartOpt{acp.WithStartStatus(status), acp.WithStartName(first(t.Tool, "manus"))}
		if t.Description != "" && t.Description != title {
			opts = append(opts, acp.WithStartContent([]acp.ToolCallContent{acp.ToolContent(acp.TextBlock(t.Description))}))
		}
		update = acp.StartToolCall(acp.ToolCallId(first(t.ActionID, e.ID)), title, opts...)
	case "plan_update":
		entries := make([]acp.PlanEntry, 0, len(e.Plan.Steps))
		for _, step := range e.Plan.Steps {
			entry := acp.PlanEntry{Content: step.Title, Priority: acp.PlanEntryPriorityMedium, Status: acp.PlanEntryStatusPending}
			switch step.Status {
			case "doing":
				entry.Status = acp.PlanEntryStatusInProgress
			case "done":
				entry.Status = acp.PlanEntryStatusCompleted
			case "failed":
				entry.Content = "[failed] " + step.Title
			}
			entries = append(entries, entry)
		}
		update = acp.UpdatePlan(entries...)
	case "error_message":
		if !replay {
			return nil
		}
		update = acp.UpdateAgentMessageText(first(e.Error.Content, e.Error.Type, "Manus task failed") + "\n\n")
	default:
		return nil
	}
	return notify(ctx, id, update)
}

func (s *session) link() string { return "https://manus.im/app/" + url.PathEscape(s.TaskID) }

func (a *Agent) waiting(ctx context.Context, s *session, w manus.Waiting, answered bool) error {
	s.ApprovalID = ""
	if w.Type == "messageAskUser" || w.Type == "cascadeAskUser" {
		if answered {
			return nil
		}
		return notify(ctx, s.id, acp.UpdateAgentMessageText(first(w.Description, "Please answer the question in Manus: "+s.link())))
	}
	// Some ACP clients automatically allow permission requests. Only a new
	// user prompt with this exact event ID may approve this one command.
	if w.Type == "terminalExecute" && w.ID != "" {
		command, dir, err := a.api.Command(ctx, s.TaskID, w.ID)
		if err == nil {
			text := fmt.Sprintf("Manus requests a terminal command in %q:\n\n%q\n\nTo approve it once, reply with `/manus approve %s`. A different instruction skips the action. [Review in Manus](%s)", dir, command, w.ID, s.link())
			if err := notify(ctx, s.id, acp.UpdateAgentMessageText(text)); err != nil {
				return err
			}
			s.ApprovalID = w.ID
			return nil
		}
	}
	text := fmt.Sprintf("%s\n\n[Review in Manus](%s), then send `/manus sync` to fetch progress. A new instruction skips the pending action.", first(w.Description, "Manus needs confirmation."), s.link())
	return notify(ctx, s.id, acp.UpdateAgentMessageText(text))
}
