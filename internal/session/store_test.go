package session

import (
	"testing"
)

func TestSessionIsolation(t *testing.T) {
	dir := t.TempDir()
	a, err := NewStore(dir, Target{}, "")
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.Create(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Restore("../other", s.Cwd, nil); err == nil {
		t.Fatal("path traversal")
	}
	if _, err := a.Restore(s.ID, t.TempDir(), nil); err == nil {
		t.Fatal("different cwd")
	}
	other, err := NewStore(dir, Target{}, "")
	if err != nil {
		t.Fatal(err)
	}
	active, err := a.Open(s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Restore(s.ID, s.Cwd, nil); err == nil {
		t.Fatal("concurrent session accepted")
	}
	active.Close()
	other.target.Device.DeviceID = "another-device"
	if _, err := other.Restore(s.ID, s.Cwd, nil); err == nil {
		t.Fatal("different execution target accepted")
	}
}
