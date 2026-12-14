package tests

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
)

func TestPTYIndependentStartAndStopDuringReadiness(t *testing.T) {
	root := t.TempDir()
	probed := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case probed <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	for _, id := range []string{"alpha", "bravo"} {
		dir := filepath.Join(root, id)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		service := map[string]any{
			"run":  map[string]any{"command": []string{os.Args[0]}},
			"env":  map[string]string{"SH_TUI_FIXTURE": "1", "SH_PID_FILE": filepath.Join(dir, "pid")},
			"stop": map[string]int{"timeout_seconds": 1},
		}
		if id == "alpha" {
			service["ready"] = map[string]string{"http": server.URL}
		}
		doc := map[string]any{"version": 1, "project": map[string]string{"id": id, "name": id}, "services": map[string]any{"web": service}}
		data, err := yaml.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "stackharbor.yaml"), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	pid := func(name string) int {
		data, _ := os.ReadFile(filepath.Join(root, name, "pid"))
		n, _ := strconv.Atoi(string(data))
		return n
	}
	cmd, master, _, _, _ := terminalFixtureAtRoot(t, false, root, "")
	// Ask this isolated foreground fixture to clean up even on assertion failure.
	defer func() {
		if cmd.ProcessState == nil {
			master.Write([]byte("q"))
			cmd.Wait()
		}
	}()
	press := func(keys string) {
		t.Helper()
		if _, err := fmt.Fprint(master, keys); err != nil {
			t.Fatal(err)
		}
	}
	press("js")
	select {
	case <-probed:
	case <-time.After(8 * time.Second):
		t.Fatal("first service did not enter readiness probe")
	}
	wait(t, func() bool { return pid("alpha") > 0 })
	a := pid("alpha")
	press("js")
	wait(t, func() bool { return pid("bravo") > 0 })
	b := pid("bravo")
	if syscall.Kill(a, 0) != nil || syscall.Kill(b, 0) != nil {
		t.Fatal("expected two concurrent children")
	}
	press("kx")
	wait(t, func() bool { return syscall.Kill(a, 0) == syscall.ESRCH })
	if syscall.Kill(b, 0) != nil || pid("bravo") != b {
		t.Fatal("stopping first service disturbed the second")
	}
	press("q")
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}
