package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/szhjia/stackharbor/internal/inventory"
	"github.com/szhjia/stackharbor/internal/logs"
	"github.com/szhjia/stackharbor/internal/model"
	"github.com/szhjia/stackharbor/internal/sessionhost"
)

func TestBrowserFixtureListener(t *testing.T) {
	address := os.Getenv("STACKHARBOR_FIXTURE_LISTEN")
	if address == "" {
		t.Skip("browser fixture child process")
	}
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if path := os.Getenv("STACKHARBOR_FIXTURE_PORT_FILE"); path != "" {
		if err := os.WriteFile(path, []byte(strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	fmt.Println("fixture ready")
	for {
		connection, err := listener.Accept()
		if err != nil {
			t.Fatal(err)
		}
		connection.Close()
	}
}

// Opt-in fixture owns all roots, child processes and private discovery state.
// It serves the actual embedded UI with the production gateway/session protocol.
func TestBrowserFixture(t *testing.T) {
	dir := os.Getenv("STACKHARBOR_BROWSER_FIXTURE")
	if dir == "" {
		t.Skip("manual browser verification fixture")
	}
	ns := namespace(t)
	t.Setenv("STACKHARBOR_CACHE_DIR", ns)
	root := filepath.Join(t.TempDir(), "harbor-cafe")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	reservation, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	apiPort := reservation.Addr().(*net.TCPAddr).Port
	apiAddress := reservation.Addr().String()
	reservation.Close()
	listenerCommand := []string{os.Args[0], "-test.run=^TestBrowserFixtureListener$"}
	api := model.Service{ID: "cafe/api", Name: "Cafe API", Kind: "service", Cwd: root, Command: listenerCommand,
		Env: map[string]string{"STACKHARBOR_FIXTURE_LISTEN": apiAddress}, Ready: &model.ReadyProbe{TCP: apiAddress, TimeoutSeconds: 10},
		Ports: []model.Port{{Number: apiPort}}, Stop: model.StopPolicy{TimeoutSeconds: 1}}
	build := model.Service{ID: "cafe/build", Name: "Build assets", Kind: "task", Cwd: root,
		Command: []string{"/bin/sh", "-c", "printf 'build fixture complete\n'"}, Task: &model.TaskSpec{}}
	host, err := sessionhost.New(context.Background(), model.Workspace{Root: root,
		Projects: []model.Project{{ID: "cafe", Services: []model.Service{api, build}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close(context.Background())
	if err = host.Controller().Start(context.Background(), []model.ServiceID{"cafe/api"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2005; i++ {
		host.Controller().Logs().Append(logs.Entry{ServiceID: "cafe/api", ProjectID: "cafe", Text: "fixture retained output"})
	}
	host.Controller().Logs().Append(logs.Entry{ServiceID: "cafe/api", ProjectID: "cafe", Text: "<img src=x onerror=alert(1)>"})
	secondRoot := filepath.Join(t.TempDir(), "worker-dock")
	if err = os.Mkdir(secondRoot, 0700); err != nil {
		t.Fatal(err)
	}
	portFile := filepath.Join(secondRoot, "fixture-port")
	external := exec.Command(listenerCommand[0], listenerCommand[1:]...)
	external.Env = append(os.Environ(), "STACKHARBOR_FIXTURE_LISTEN=127.0.0.1:0", "STACKHARBOR_FIXTURE_PORT_FILE="+portFile)
	if err := external.Start(); err != nil {
		t.Fatal(err)
	}
	externalDone := make(chan struct{})
	go func() { _ = external.Wait(); close(externalDone) }()
	defer func() { _ = external.Process.Kill(); <-externalDone }()
	var externalPort int
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		data, _ := os.ReadFile(portFile)
		if externalPort, _ = strconv.Atoi(string(data)); externalPort > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if externalPort == 0 {
		t.Fatal("fixture listener did not publish its port")
	}
	worker := model.Service{ID: "dock/worker", Name: "Dock worker", Cwd: secondRoot, Command: []string{"false"}, Ports: []model.Port{{Number: externalPort}}}
	second, err := sessionhost.New(context.Background(), model.Workspace{Root: secondRoot,
		Projects: []model.Project{{ID: "dock", Services: []model.Service{worker}}}})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close(context.Background())
	ports, err := json.Marshal(map[string]int{"api": apiPort, "external": externalPort, "externalPID": external.Process.Pid})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "ports.json"), ports, 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	collector := inventory.New(registrySource{ns}, inventory.Options{})
	g := NewGateway(address, Options{Namespace: ns, DevelopmentOrigin: os.Getenv("STACKHARBOR_BROWSER_DEV_ORIGIN"), Collect: func(ctx context.Context) (inventory.Inventory, error) {
		v, e := collector.Collect(ctx)
		if _, err := os.Stat(filepath.Join(dir, "stale")); err == nil {
			for i := range v.Sessions {
				v.Sessions[i].Stale = true
				if v.Sessions[i].Snapshot != nil {
					v.Sessions[i].Snapshot.ObservedAt = time.Now().Add(-10 * time.Second)
				}
			}
		}
		return v, e
	}})
	g.Start(ctx)
	server := &http.Server{Handler: g, ReadHeaderTimeout: 5 * time.Second}
	go server.Serve(listener)
	defer func() { server.Close() }()
	if err = os.WriteFile(filepath.Join(dir, "backend-url"), []byte("http://"+address), 0600); err != nil {
		t.Fatal(err)
	}
	credential := func() {
		token, e := g.auth.issue()
		if e != nil {
			t.Fatal(e)
		}
		origin := "http://" + address
		if dev := os.Getenv("STACKHARBOR_BROWSER_DEV_ORIGIN"); dev != "" {
			origin = dev
		}
		if e = os.WriteFile(filepath.Join(dir, "url"), []byte(origin+"/#token="+token), 0600); e != nil {
			t.Fatal(e)
		}
	}
	credential()
	primaryClosed := false
	if err := os.WriteFile(filepath.Join(dir, "session-id"), []byte(host.SessionInfo().SessionID), 0600); err != nil {
		t.Fatal(err)
	}
	nextCredential := time.Now().Add(15 * time.Second)
	deadline := time.Now().Add(8 * time.Minute)
	for time.Now().Before(deadline) {
		if _, err = os.Stat(filepath.Join(dir, "stop")); err == nil {
			break
		}
		if _, err = os.Stat(filepath.Join(dir, "append-log")); err == nil {
			os.Remove(filepath.Join(dir, "append-log"))
			host.Controller().Logs().Append(logs.Entry{ServiceID: "cafe/api", ProjectID: "cafe", Stream: "stdout", Text: "live acceptance appended output"})
		}
		if _, err = os.Stat(filepath.Join(dir, "close-primary")); err == nil && !primaryClosed {
			if err = host.Close(context.Background()); err != nil {
				t.Fatal(err)
			}
			primaryClosed = true
		}
		if _, err = os.Stat(filepath.Join(dir, "disconnect")); err == nil {
			os.Remove(filepath.Join(dir, "disconnect"))
			server.Close()
			if err = os.WriteFile(filepath.Join(dir, "disconnected"), []byte("1"), 0600); err != nil {
				t.Fatal(err)
			}
			time.Sleep(1500 * time.Millisecond)
			listener, err = net.Listen("tcp4", address)
			if err != nil {
				t.Fatal(err)
			}
			server = &http.Server{Handler: g, ReadHeaderTimeout: 5 * time.Second}
			go server.Serve(listener)
		}
		if time.Now().After(nextCredential) {
			credential()
			nextCredential = time.Now().Add(15 * time.Second)
		}
		time.Sleep(100 * time.Millisecond)
	}
	cancel()
}
