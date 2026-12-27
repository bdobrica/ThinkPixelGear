package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const checkpointThread = "11111111-2222-4333-8444-555555555555"
const checkpointTurn = "11111111-2222-4333-8444-666666666666"

func TestSessionCheckpointScopeAndReset(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	if err := checkHistoryDirectory(filepath.Join(dir, "probe"), true); errors.Is(err, errHistoryPlatform) {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}
	checkout := func(name string) disclosureCheck {
		cwd := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Join(cwd, ".git"), 0700); err != nil {
			t.Fatal(err)
		}
		d, err := newDisclosureCheck(cwd, nil)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	d := checkout("work")
	id := "s-" + rand.Text()
	c, err := lockSessionCheckpoint(d, id, true)
	if err != nil {
		t.Fatal(err)
	}
	s := promptSession{checkpoint: c, task: taskState{hasPriorTurn: true, resolution: openInvestigation}}
	defer s.closeOrdinary()
	digest := strings.Repeat("a", 64)
	c.record = sessionRecord{
		Version: 1, ID: id, Host: digest, Access: digest, Disclosure: digest, OriginalProvider: "openai",
		Active:  savedBranch{ID: checkpointThread, Provider: "openai", LastTurn: checkpointTurn},
		HasTask: true, Resolution: openInvestigation,
	}
	if err := c.save(); err != nil {
		t.Fatal(err)
	}
	pressure := taskPressure{Attempts: 2, Failures: 2, Active: 17 * time.Minute}
	s.task.pressure = pressure
	if err := s.saveCheckpointTask(); err != nil {
		t.Fatal(err)
	}
	if err := c.read(id); err != nil || c.record.Pressure != pressure {
		t.Fatalf("saved task pressure = %+v, %v", c.record.Pressure, err)
	}
	if other, err := lockSessionCheckpoint(d, id, false); err == nil {
		other.lock.Close()
		t.Fatal("two launchers acquired the same saved session")
	}
	if _, err := lockSessionCheckpoint(checkout("other"), id, false); !errors.Is(err, errNoSavedSession) {
		t.Fatalf("checkout scope: %v", err)
	}
	if result := s.resetTask(); !strings.HasPrefix(result, "Task state reset.") || s.task.hasPriorTurn {
		t.Fatal(result)
	}
	s.closeOrdinary()
	reopened, err := lockSessionCheckpoint(d, id, false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.lock.Close()
	if reopened.record.HasTask || reopened.record.Pressure != (taskPressure{}) ||
		reopened.record.Resolution != resolutionUnknown || reopened.record.Active.ID != checkpointThread {
		t.Fatalf("reset record = %+v", reopened.record)
	}
}

func TestReopenBranchRequiresSavedPermissionsAndTurn(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ephemeral  bool
		staleTurn  bool
		changeMode bool
		planMode   bool
		want       string
	}{
		{name: "matches saved branch"},
		{name: "ephemeral", ephemeral: true, want: "inactive ordinary branch"},
		{name: "stale turn", staleTurn: true, want: "changed since its last checkpoint"},
		{name: "sandbox changed", changeMode: true, want: "did not preserve"},
		{name: "collaboration preset", planMode: true, want: "conflicting collaboration preset"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, sent := providerTestSession(t, "fresh")
			r := sessionRecord{
				OriginalProvider: "openai",
				Active:           savedBranch{ID: checkpointThread, Provider: "openai", LastTurn: checkpointTurn},
				Access:           sessionAccess(s.originalAccess, nil),
			}
			read := providerTestOpened(s, checkpointThread, "openai", "", "sample", "low", tc.ephemeral)
			read["thread"].(map[string]any)["status"] = map[string]string{"type": "notLoaded"}
			response := providerTestOpened(s, checkpointThread, "openai", "", "sample", "low", false)
			mode := "default"
			turn := checkpointTurn
			if tc.staleTurn {
				turn = checkpointThread
			}
			if tc.changeMode {
				response["sandbox"] = json.RawMessage(`{"type":"dangerFullAccess"}`)
			}
			if tc.planMode {
				mode = "plan"
			}
			response["collaborationMode"] = map[string]any{"mode": mode, "settings": map[string]string{"model": "sample", "reasoning_effort": "low"}}
			response["initialTurnsPage"] = map[string]any{"data": []map[string]string{{"id": turn, "status": "completed"}}}
			replies := providerTestResult(t, 1, map[string]any{"thread": read["thread"]}) + providerTestResult(t, 2, response)
			s.server = newAppServer(strings.NewReader(replies), sent)
			opened, err := s.reopenBranch(r, r.Active)
			if tc.want == "" {
				if err != nil || opened.Thread.lastTurnID != checkpointTurn {
					t.Fatalf("resume: %+v, %v", opened.Thread, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("resume error = %v, want %q", err, tc.want)
			}
			if tc.ephemeral {
				providerTestCalls(t, sent, "thread/read")
			} else {
				providerTestCalls(t, sent, "thread/read", "thread/resume")
			}
		})
	}
}

func TestResumeRejectsNativeIDsAndActivePrivacy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		id      string
		private bool
	}{
		{name: "native thread", id: checkpointThread},
		{name: "privacy hold", id: "s-" + rand.Text(), private: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent bytes.Buffer
			s := promptSession{server: newAppServer(strings.NewReader(""), &sent), privateRequested: tc.private}
			if err := s.resumeOrdinary(tc.id); err == nil || sent.Len() != 0 {
				t.Fatalf("resume request escaped local checks: %s, %v", &sent, err)
			}
		})
	}
}
