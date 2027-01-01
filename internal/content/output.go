package content

import (
	"cmp"
	"net/url"
	"path"
	"regexp"
	"strings"

	acp "github.com/caelis-labs/acp-go-sdk"
	"github.com/fanlv/manus-acp/internal/manus"
)

var markdownLink = regexp.MustCompile(`!?\[([^\]\n]*)\]\((<[^>\n]+>|[^)\n]+)\)`)

// A sandbox path has no meaning on the client. Send each downloadable
// attachment once as a standard content block, including on session/load.
func messageUpdates(msg manus.EventMessage, user bool) []acp.SessionUpdate {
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
		name = cmp.Or(name, "attachment")
		u, err := url.Parse(file.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
			text += "\n\n" + name
			continue
		}
		// Keep the author's link label in the message and send the download
		// URL in the resource link.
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
	updates := make([]acp.SessionUpdate, 0, len(links)+1)
	emit := acp.UpdateAgentMessage
	if user {
		emit = acp.UpdateUserMessage
	}
	if text = strings.Trim(text, "\n"); text != "" {
		if !user {
			text += "\n\n"
		}
		updates = append(updates, emit(acp.TextBlock(text)))
	}
	for _, block := range links {
		updates = append(updates, emit(block))
	}
	return updates
}

// Updates renders one event. User messages are only echoed during history replay.
func Updates(e manus.Event, replay bool) []acp.SessionUpdate {
	var update acp.SessionUpdate
	switch e.Type {
	case "user_message":
		if !replay {
			return nil
		}
		return messageUpdates(e.User, true)
	case "assistant_message":
		return messageUpdates(e.Assistant, false)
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
		title := cmp.Or(t.Brief, t.Description, t.Message.Action, t.Tool, "Manus")
		opts := []acp.ToolCallStartOpt{acp.WithStartStatus(status), acp.WithStartName(cmp.Or(t.Tool, "manus"))}
		if t.Description != "" && t.Description != title {
			opts = append(opts, acp.WithStartContent([]acp.ToolCallContent{acp.ToolContent(acp.TextBlock(t.Description))}))
		}
		update = acp.StartToolCall(acp.ToolCallId(cmp.Or(t.ActionID, e.ID)), title, opts...)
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
		update = acp.UpdateAgentMessageText(cmp.Or(e.Error.Content, e.Error.Type, "Manus task failed") + "\n\n")
	default:
		return nil
	}
	return []acp.SessionUpdate{update}
}
