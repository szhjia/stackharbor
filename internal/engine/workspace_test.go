package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/supervisor"
)

func TestSaveOpenedWorkspacePreservesRecordOnWriteFailure(t *testing.T) {
	s := testServer(t)
	root, namespace := registered(t), privateTemp(t)
	request := OpenRequest{Root: root, Namespace: namespace, Workspace: filepath.Join(root, "first.workspace.yaml")}
	key := workspaceKey(namespace, root)
	previous := newWorkspaceState(request)
	s.state.entries[key] = previous
	s.state.directory = filepath.Join(s.state.directory, "missing")

	request.Workspace = filepath.Join(root, "second.workspace.yaml")
	if err := s.saveOpenedWorkspace(key, request, &recoveryScope{BootID: "new-boot"}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected catalogue write failure, got %v", err)
	}
	if got := s.state.entries[key]; got != previous || got.Record.Workspace == request.Workspace || got.RecoveryScope != nil {
		t.Fatalf("failed write changed the saved record: %+v", got)
	}
}

func TestAddWorkspaceRejectsInvalidDependencyGraph(t *testing.T) {
	s := testServer(t)
	root, namespace := registered(t), privateTemp(t)
	path := filepath.Join(root, "stackharbor.yaml")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	invalid := append(append([]byte{}, body...), []byte("    requires: [{node: absent/service/api, condition: started}]\n")...)
	if err = os.WriteFile(path, invalid, 0600); err != nil {
		t.Fatal(err)
	}
	shell := filepath.Join(privateTemp(t), "fixture-shell")
	if err = os.WriteFile(shell, []byte("#!/bin/sh\nprintf '%s' '[\"PATH=/usr/bin:/bin\"]' >&0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	request, err := json.Marshal(map[string]string{"root": root})
	if err != nil {
		t.Fatal(err)
	}
	add := func() *httptest.ResponseRecorder {
		res := httptest.NewRecorder()
		s.workspaceAPI(namespace, res, httptest.NewRequest(http.MethodPost, "/api/v1/workspaces", bytes.NewReader(request)))
		return res
	}
	if res := add(); res.Code != http.StatusBadRequest {
		t.Fatalf("Add accepted a broken dependency graph: HTTP %d %s", res.Code, res.Body)
	}
	if got := s.catalogue(namespace); len(got) != 0 {
		t.Fatalf("Add saved an invalid workspace: %+v", got)
	}
	store, err := readState(s.state.directory)
	if err != nil || len(store.entries) != 0 {
		t.Fatalf("invalid workspace modified the on-disk catalogue: %+v %v", store, err)
	}
	_, err = s.Open(t.Context(), OpenRequest{Root: root, Namespace: namespace, Environment: []string{"PATH=/usr/bin:/bin"}})
	var apiErr *control.APIError
	if !errors.As(err, &apiErr) || apiErr.Code != "invalid_request" {
		t.Fatalf("Open accepted the same broken graph: %v", err)
	}
	if err = os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	if res := add(); res.Code != http.StatusOK || len(s.catalogue(namespace)) != 1 {
		t.Fatalf("Add did not save the repaired workspace: HTTP %d %s", res.Code, res.Body)
	}
}

func TestManagedOpenBindsExplicitConfigurationToLiveSession(t *testing.T) {
	s := testServer(t)
	root, namespace := registered(t), privateTemp(t)
	first := filepath.Join(root, "first.workspace.yaml")
	second := filepath.Join(root, "second.workspace.yaml")
	for path, contents := range map[string]string{
		first:  "version: 2\nroot: .\ndiscover: false\nregistrations: [stackharbor.yaml]\n",
		second: "version: 2\nroot: .\ndiscover: false\nregistrations: [other.yaml]\n",
		filepath.Join(root, "other.yaml"): "version: 2\nproject: {id: demo, name: Other}\nservices:\n" +
			"  api:\n    run: {command: [/usr/bin/true]}\n",
	} {
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	r := OpenRequest{Root: root, Namespace: namespace, Environment: []string{"PATH=/usr/bin:/bin"}}
	open := func(file string) string {
		t.Helper()
		r.Workspace = file
		info, err := s.Open(t.Context(), r)
		if err != nil {
			t.Fatal(err)
		}
		return info.SessionID
	}
	current := func() *hosted {
		t.Helper()
		s.mu.Lock()
		defer s.mu.Unlock()
		host := s.hosts[workspaceKey(namespace, root)]
		if host == nil {
			t.Fatal("missing managed host")
		}
		return host
	}
	closeCurrent := func() {
		t.Helper()
		if err := current().host.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	id := open(first)
	if open("") != id || open(filepath.Base(first)) != id {
		t.Fatal("root-only or equivalent explicit attach replaced the live session")
	}
	r.Workspace = second
	for name, call := range map[string]func() error{
		"open":   func() error { _, err := s.Open(t.Context(), r); return err },
		"reload": func() error { _, err := s.reload(t.Context(), r); return err },
		"add":    func() error { return s.addWorkspace(t.Context(), r) },
	} {
		t.Run(name, func(t *testing.T) {
			var apiErr *control.APIError
			if err := call(); !errors.As(err, &apiErr) || apiErr.Code != "plan_conflict" {
				t.Fatalf("expected conflicting configuration to fail: %v", err)
			}
		})
	}
	if got := current().host.Controller().Snapshot().Services[0].Spec.Command[0]; got != "/bin/sleep" {
		t.Fatalf("conflicting requests changed the live profile: %q", got)
	}

	closeCurrent()
	secondID := open(second)
	if secondID == id || s.catalogue(namespace)[0].Workspace != second {
		t.Fatal("reopening did not persist the chosen profile")
	}
	closeCurrent()
	if open("") == secondID {
		t.Fatal("offline open returned an ended session")
	}
	if got := current().host.Controller().Snapshot().Services[0].Spec.Command[0]; got != "/usr/bin/true" {
		t.Fatalf("offline open by root did not use the saved profile: %q", got)
	}
}

func TestManagedOpenFailurePreservesWorkspaceProfile(t *testing.T) {
	s := testServer(t)
	root, namespace := registered(t), privateTemp(t)
	first := filepath.Join(root, "first.workspace.yaml")
	second := filepath.Join(root, "second.workspace.yaml")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("version: 2\nroot: .\ndiscover: false\nregistrations: [stackharbor.yaml]\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	request := OpenRequest{Root: root, Namespace: namespace, Workspace: first, Environment: []string{"PATH=/usr/bin:/bin"}}
	if _, err := s.Open(t.Context(), request); err != nil {
		t.Fatal(err)
	}
	host := s.hosts[workspaceKey(namespace, root)].host
	if err := host.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	cataloguePath := filepath.Join(s.state.directory, "workspaces.json")
	before, err := os.ReadFile(cataloguePath)
	if err != nil {
		t.Fatal(err)
	}
	request.Workspace = second
	rejectSecond := func(t *testing.T) error {
		t.Helper()
		_, openErr := s.Open(t.Context(), request)
		if openErr == nil {
			t.Fatal("opening the second profile unexpectedly succeeded")
		}
		if records := s.catalogue(namespace); len(records) != 1 || records[0].Workspace != first {
			t.Fatalf("failed open changed the catalogue: %+v", records)
		}
		after, readErr := os.ReadFile(cataloguePath)
		if readErr != nil || !bytes.Equal(before, after) {
			t.Fatalf("failed open changed the persisted workspace record: %s, %v", after, readErr)
		}
		return openErr
	}
	t.Run("occupied session lock", func(t *testing.T) {
		lock, err := supervisor.AcquireIn(root, namespace, false)
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		var conflict *supervisor.SessionConflict
		if err := rejectSecond(t); !errors.As(err, &conflict) {
			t.Fatalf("expected a session lock conflict, got %v", err)
		}
	})
	t.Run("session endpoint setup fails", func(t *testing.T) {
		runDir := filepath.Join(namespace, "run")
		if err := os.Chmod(runDir, 0755); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(runDir, 0700); err != nil {
				t.Error(err)
			}
		})
		if err := rejectSecond(t); !strings.Contains(err.Error(), "unsafe private directory") {
			t.Fatalf("expected endpoint directory validation to fail, got %v", err)
		}
	})
	t.Run("catalogue write fails", func(t *testing.T) {
		stateDir := s.state.directory
		s.state.directory = filepath.Join(stateDir, "missing")
		t.Cleanup(func() { s.state.directory = stateDir })
		if err := rejectSecond(t); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected a catalogue write failure, got %v", err)
		}
	})
	request.Workspace = ""
	byRoot, err := s.Open(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	request.Workspace = first
	if byFile, err := s.Open(t.Context(), request); err != nil || byFile.SessionID != byRoot.SessionID {
		t.Fatalf("root-only open did not use the previous profile: %+v, %v", byFile, err)
	}
}
