package session

import (
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/eino-contrib/acp"
	"github.com/fanlv/manus-acp/internal/manus"
)

// Catalog indexes each state once per page, retaining existing ACP IDs and
// avoiding writes to live event cursors during a catalog refresh.
func (store *Store) Catalog() (map[string]acp.SessionInfo, error) {
	index := make(map[string]acp.SessionInfo)
	entries, err := os.ReadDir(store.dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".json")
		if !strings.HasSuffix(entry.Name(), ".json") || !sessionID.MatchString(id) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(store.dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		var state State
		if err := json.Unmarshal(data, &state); err != nil {
			return nil, err
		}
		if state.TaskID != "" && state.Target == store.target {
			index[state.TaskID] = acp.SessionInfo{SessionID: acp.SessionID(id), Cwd: state.Cwd}
		}
	}
	return index, nil
}

func (store *Store) Import(task manus.TaskSummary, cwd string, index map[string]acp.SessionInfo) (acp.SessionInfo, error) {
	if info, ok := index[task.ID]; ok {
		return info, nil
	}
	if task.ID == "" {
		return acp.SessionInfo{}, errors.New("Manus task.list returned an empty task ID")
	}
	if !filepath.IsAbs(cwd) {
		return acp.SessionInfo{}, acp.ErrInvalidParams("cwd must be absolute")
	}
	// The remote task ID fixes the execution environment. Follow-ups use
	// task.sendMessage and never task.create, regardless of launcher defaults.
	target, _ := json.Marshal(store.target)
	sum := sha256.Sum256(append(append(target, 0), task.ID...))
	id := acp.SessionID(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))
	path := filepath.Join(store.dir, string(id)+".json")
	lock := sessionLock(path)
	ok, err := lock.TryLock()
	if err != nil {
		return acp.SessionInfo{}, err
	}
	if !ok {
		return acp.SessionInfo{}, errors.New("session already in use")
	}
	defer lock.Unlock()
	if data, err := os.ReadFile(path); err == nil {
		// Another catalog connection may have imported it while we waited.
		var state State
		if err := json.Unmarshal(data, &state); err != nil {
			return acp.SessionInfo{}, err
		}
		info := acp.SessionInfo{SessionID: id, Cwd: state.Cwd}
		index[task.ID] = info
		return info, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return acp.SessionInfo{}, err
	}
	profile := store.profile
	for _, candidate := range []string{"max-medium", "max-high", "max-extra", "max-ultra", "standard", "lite", "max", "flex"} {
		if task.Profile == candidate || strings.HasSuffix(task.Profile, "-"+candidate) {
			profile = candidate
			break
		}
	}
	s := &Session{ID: id, path: path, State: State{Cwd: cwd, Target: store.target, Profile: profile,
		TaskID: task.ID, BoundProject: task.ProjectID, Status: task.Status}}
	if err := s.Save(); err != nil {
		return acp.SessionInfo{}, err
	}
	info := acp.SessionInfo{SessionID: id, Cwd: cwd}
	index[task.ID] = info
	return info, nil
}
