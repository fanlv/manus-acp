package session

import (
	"os"
	"testing"

	"github.com/fanlv/manus-acp/internal/manus"
)

func TestCatalogKeepsExistingIdentityAndCursor(t *testing.T) {
	store, err := NewStore(t.TempDir(), Target{}, "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.TaskID, s.LastEvent, s.Status = "old-task", "saved-cursor", "waiting"
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(s.path)
	index, err := store.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	info, err := store.Import(manus.TaskSummary{ID: s.TaskID, Status: "stopped"}, t.TempDir(), index)
	if err != nil || info.SessionID != s.ID || info.Cwd != s.Cwd {
		t.Fatal(info, err)
	}
	after, _ := os.ReadFile(s.path)
	if string(before) != string(after) {
		t.Fatal("catalog overwrote active state")
	}
}

func TestImportedTaskRestoresAcrossRestartAndTargetIsolation(t *testing.T) {
	dir, cwd := t.TempDir(), t.TempDir()
	target := Target{API: "https://api.manus.ai/v2"}
	store, _ := NewStore(dir, target, "")
	index, _ := store.Catalog()
	task := manus.TaskSummary{ID: "ui-task", Profile: "manus-1.6-max-high", ProjectID: "project", Status: "stopped"}
	info, err := store.Import(task, cwd, index)
	if err != nil {
		t.Fatal(err)
	}
	restarted, _ := NewStore(dir, target, "")
	s, err := restarted.Restore(info.SessionID, cwd, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.TaskID != task.ID || s.Profile != "max-high" || s.BoundProject != "project" {
		t.Fatal(s.State)
	}
	target.Device.DeviceID = "another-device"
	other, _ := NewStore(dir, target, "")
	index, _ = other.Catalog()
	if len(index) != 0 {
		t.Fatal("mixed launcher targets")
	}
	if _, err := other.Restore(info.SessionID, cwd, nil); err == nil {
		t.Fatal("accepted changed launcher target")
	}
}
