package engine

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/szhjia/stackharbor/internal/control"
	"github.com/szhjia/stackharbor/internal/model"
	"github.com/szhjia/stackharbor/internal/process"
)

func startTestRecoveryEngine(t *testing.T, ctx context.Context, runtimeDir, stateDir string) (*Client, func()) {
	t.Helper()
	life, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	var serveErr error
	go func() {
		serveErr = Serve(life, Options{RuntimeDir: runtimeDir, StateDir: stateDir, IdleTimeout: time.Hour})
		close(done)
	}()
	var once sync.Once
	shutdown := func() {
		once.Do(func() {
			stop()
			select {
			case <-done:
				if serveErr != nil {
					t.Error(serveErr)
				}
			case <-time.After(5 * time.Second):
				t.Error("engine shutdown timed out")
			}
		})
	}
	t.Cleanup(shutdown)
	for {
		if client, err := Connect(ctx); err == nil {
			t.Cleanup(func() { _ = client.Close() })
			return client, shutdown
		}
		select {
		case <-done:
			t.Fatalf("engine exited before publishing its endpoint: %v", serveErr)
		case <-ctx.Done():
			t.Fatal("engine startup timed out", ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func TestRecoveryAcknowledgementSurvivesEngineRestart(t *testing.T) {
	seed, root, ns, _ := interruptedMutation(t, true)
	runtimeDir, stateDir := privateTemp(t), seed.state.directory
	t.Setenv("STACKHARBOR_ENGINE_RUNTIME_DIR", runtimeDir)
	t.Setenv("STACKHARBOR_ENGINE_STATE_DIR", stateDir)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	client, stop := startTestRecoveryEngine(t, ctx, runtimeDir, stateDir)
	query := url.Values{"root": {root}, "namespace": {ns}}
	recoveryPath := "/engine/v1/recovery?" + query.Encode()
	var plan RecoveryPlan
	if err := client.Do(ctx, "GET", recoveryPath, nil, &plan); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Open(ctx, OpenRequest{Root: root, Namespace: ns, Environment: []string{"PATH=/usr/bin:/bin"}}); err == nil {
		t.Fatal("unacknowledged workspace opened")
	}
	var result map[string]bool
	if err := client.Do(ctx, "POST", "/engine/v1/recovery", recoveryRequest{Root: root, Namespace: ns, Action: "acknowledge", PlanID: plan.PlanID, ReviewedUnknown: true}, &result); err != nil || !result["recovered"] {
		t.Fatal("recovery acknowledgment failed", result, err)
	}
	// Restart before opening/closing any workspace: a clean close must not be
	// needed to make the acknowledgment durable.
	stop()
	client, _ = startTestRecoveryEngine(t, ctx, runtimeDir, stateDir)
	var api *control.APIError
	if err := client.Do(ctx, "GET", recoveryPath, nil, &plan); !errors.As(err, &api) || api.Code != "not_found" {
		t.Fatal("acknowledged recovery reappeared after restart", err)
	}
	info, err := client.Open(ctx, OpenRequest{Root: root, Namespace: ns, Environment: []string{"PATH=/usr/bin:/bin"}})
	if err != nil || info.SessionID == "" {
		t.Fatal("recovered workspace could not reopen", info, err)
	}
}

func TestRecoveryClientFixture(t *testing.T) {
	if os.Getenv("SH_RECOVERY_CLIENT_FIXTURE") == "1" {
		time.Sleep(30 * time.Second)
	}
}

func TestOpenRechecksTimedOutRebootInspectionWithTerminalAtRoot(t *testing.T) {
	s, root, ns, key := interruptedMutation(t, true)
	api := filepath.Join(root, "api")
	if err := os.Mkdir(api, 0700); err != nil {
		t.Fatal(err)
	}
	registration := "version: 2\nproject: {id: demo, name: Demo}\ncontext: {cwd: api}\nservices:\n  api:\n    run: {command: [/bin/sleep, '60']}\n"
	if err := os.WriteFile(filepath.Join(root, "stackharbor.yaml"), []byte(registration), 0600); err != nil {
		t.Fatal(err)
	}
	request := OpenRequest{Root: root, Namespace: ns, Environment: []string{"PATH=/usr/bin:/bin"}}
	w, _, err := loadManagedWorkspace(s.ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.saveOpenedWorkspace(key, request, captureRecoveryScope(w, "previous")); err != nil {
		t.Fatal(err)
	}
	s.state, err = readState(s.state.directory)
	if err != nil {
		t.Fatal(err)
	}
	s.bootID = "current"
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	terminal := exec.Command(executable, "-test.run=^TestRecoveryClientFixture$", "--", "--root", root)
	terminal.Env = append(os.Environ(), "SH_RECOVERY_CLIENT_FIXTURE=1")
	terminal.Dir = root
	if err := terminal.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = terminal.Process.Kill(); _ = terminal.Wait() }()
	s.recoveryChecks = map[string]RecoveryCheck{key: {State: "blocked", Findings: []RecoveryFinding{{Code: "inspection_unavailable"}}}}
	defer s.recoveryWG.Wait()
	info, err := s.Open(s.ctx, request)
	if err != nil || info.SessionID == "" {
		t.Fatalf("explicit open did not wait for a fresh check: %+v %v", info, err)
	}
	if _, err := process.CreatedMillis(s.ctx, int32(terminal.Process.Pid)); err != nil {
		t.Fatalf("recovery stopped the unrelated process: %v", err)
	}
	if sessions, processes, operations := s.counts(); sessions != 1 || processes != 0 || operations != 0 {
		t.Fatalf("unexpected replay: sessions=%d processes=%d operations=%d", sessions, processes, operations)
	}
	restored, err := readState(s.state.directory)
	if err != nil {
		t.Fatal(err)
	}
	if entry := restored.entries[key]; entry == nil || entry.RecoveryRequired || entry.Mutation || len(entry.Attempts) != 0 || entry.RecoveryScope == nil || entry.RecoveryScope.BootID != s.bootID {
		t.Fatalf("recovered journal not durable: %+v", entry)
	}
}

func TestStartupRecoveryChecksRealProcessesAndPortsBeforeReopening(t *testing.T) {
	seed := testServer(t)
	cleanRoot, portRoot, liveRoot, legacyRoot, ns := registered(t), registered(t), registered(t), registered(t), privateTemp(t)
	listener, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.LocalAddr().(*net.UDPAddr).Port
	child := exec.Command("/bin/sleep", "30")
	child.Dir = liveRoot
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
	bootID := process.BootID()
	if bootID == "" {
		t.Fatal("test requires the platform's boot identity")
	}
	priorBoot := "00000000-0000-4000-8000-000000000000"
	if bootID == priorBoot {
		t.Fatal("fixture ID must differ from the active boot")
	}
	for _, root := range []string{cleanRoot, portRoot, liveRoot, legacyRoot} {
		key := workspaceKey(ns, root)
		entry := &workspaceState{Mutation: true, MutationAction: "start", Record: WorkspaceRecord{Root: root, Namespace: ns}, Attempts: map[string]attempt{}}
		if root != legacyRoot {
			entry.RecoveryScope = &recoveryScope{BootID: priorBoot, Directories: []string{root}}
		}
		if root == portRoot {
			entry.RecoveryScope.Ports = []int{port}
		}
		if root == cleanRoot {
			// Model a recycled PID from the previous boot. Only the original
			// identity was in this workspace and the current process stays alive.
			entry.Attempts["previous"] = attempt{Processes: []model.ProcessIdentity{{PID: int32(os.Getpid()), CreatedMillis: 1}}}
		}
		seed.state.entries[key] = entry
	}
	if err = seed.state.saveLocked(); err != nil {
		t.Fatal(err)
	}
	runtimeDir, stateDir := privateTemp(t), seed.state.directory
	t.Setenv("STACKHARBOR_ENGINE_RUNTIME_DIR", runtimeDir)
	t.Setenv("STACKHARBOR_ENGINE_STATE_DIR", stateDir)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	client, stop := startTestRecoveryEngine(t, ctx, runtimeDir, stateDir)
	path := "/engine/v1/workspaces?namespace=" + url.QueryEscape(ns)
	read := func() map[string]WorkspaceRecord {
		t.Helper()
		var catalogue struct{ Workspaces []WorkspaceRecord }
		for {
			if err := client.Do(ctx, "GET", path, nil, &catalogue); err != nil {
				t.Fatal(err)
			}
			if !slices.ContainsFunc(catalogue.Workspaces, func(entry WorkspaceRecord) bool {
				return entry.Recovery != nil && entry.Recovery.State == "checking"
			}) {
				out := make(map[string]WorkspaceRecord)
				for _, entry := range catalogue.Workspaces {
					out[entry.Root] = entry
				}
				return out
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	entries := read()
	if entry := entries[cleanRoot]; entry.State != "offline" || entry.Recovery == nil || entry.Recovery.State != "recovered" || entry.Session != nil {
		t.Fatalf("clean workspace was not recovered offline: %+v", entry)
	}
	for _, expected := range []struct {
		root    string
		finding RecoveryFinding
	}{{portRoot, RecoveryFinding{Code: "port_in_use", Port: port}}, {liveRoot, RecoveryFinding{Code: "workspace_process_present", PID: int32(child.Process.Pid)}}, {legacyRoot, RecoveryFinding{Code: "scope_unavailable"}}} {
		entry := entries[expected.root]
		if entry.State != "recovery_required" || entry.Recovery == nil || entry.Recovery.State != "blocked" || !slices.Contains(entry.Recovery.Findings, expected.finding) {
			t.Fatalf("wanted %+v in %+v", expected.finding, entry.Recovery)
		}
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	retry := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/recovery/check", strings.NewReader(`{"root":"`+portRoot+`"}`))
	response := httptest.NewRecorder()
	client.WorkspaceProxy(ns).ServeHTTP(response, retry)
	if response.Code != http.StatusOK || read()[portRoot].State != "offline" {
		t.Fatal("workspace did not recover after the port cleared", response.Body.String())
	}
	var identity map[string]any
	if err := client.Do(ctx, "GET", "/engine/v1/identity", nil, &identity); err != nil || identity["active_sessions"] != float64(0) || identity["active_processes"] != float64(0) || identity["operations_running"] != float64(0) {
		t.Fatalf("recovery opened a session or triggered an operation: %v %v", identity, err)
	}
	if _, err := process.CreatedMillis(ctx, int32(child.Process.Pid)); err != nil {
		t.Fatal("recovery stopped an external process", err)
	}
	stop()
	client, _ = startTestRecoveryEngine(t, ctx, runtimeDir, stateDir)
	if entry := read()[cleanRoot]; entry.State != "offline" || entry.Recovery != nil {
		t.Fatalf("recovery was not durable: %+v", entry)
	}
	info, err := client.Open(ctx, OpenRequest{Root: cleanRoot, Namespace: ns, Environment: []string{"PATH=/usr/bin:/bin"}})
	if err != nil || info.SessionID == "" {
		t.Fatalf("explicit open failed after recovery: %+v %v", info, err)
	}
}
