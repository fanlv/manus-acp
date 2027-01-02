package manusacp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"time"

	"github.com/eino-contrib/acp"
)

type catalogCursor struct {
	Archived bool   `json:"archived"`
	Remote   string `json:"remote,omitempty"`
}

func (a *Agent) ListSessions(ctx context.Context, req acp.ListSessionsRequest) (acp.ListSessionsResponse, error) {
	res := acp.ListSessionsResponse{Sessions: []acp.SessionInfo{}}
	var cursor catalogCursor
	if req.Cursor != "" {
		data, err := base64.RawURLEncoding.DecodeString(req.Cursor)
		if err != nil || json.Unmarshal(data, &cursor) != nil {
			return res, acp.ErrInvalidParams("invalid session cursor")
		}
	}
	cwd := a.catalogCwd
	if cwd == "" {
		cwd = req.Cwd
	}
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return res, err
		}
	}
	page, err := a.api.Tasks(ctx, cursor.Remote, cursor.Archived)
	if err != nil {
		return res, err
	}
	index, err := a.sessions.Catalog()
	if err != nil {
		return res, err
	}
	for _, task := range page.Tasks {
		if task.Status == "deleted" {
			continue
		}
		info, err := a.sessions.Import(task, cwd, index)
		if err != nil {
			return res, err
		}
		if req.Cwd != "" && info.Cwd != req.Cwd {
			continue
		}
		info.Title = task.Title
		stamp := max(int64(task.UpdatedAt), int64(task.LastActivityAt))
		if stamp != 0 {
			info.UpdatedAt = time.Unix(stamp, 0).UTC().Format(time.RFC3339)
		}
		res.Sessions = append(res.Sessions, info)
	}
	if page.HasMore || !cursor.Archived {
		next := catalogCursor{Archived: cursor.Archived, Remote: page.NextCursor}
		if !page.HasMore {
			next = catalogCursor{Archived: true}
		}
		data, _ := json.Marshal(next)
		res.NextCursor = base64.RawURLEncoding.EncodeToString(data)
	}
	return res, nil
}
