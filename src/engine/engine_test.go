package engine_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

// TestEngine: the Fareline engine builds from its manifest (components.yaml,
// reasonr-build from the PATH: make tools), agrees with the platform
// configurations (../../engine*.yaml), publishes the events of the model
// (pilot-model of the pinned version: make deps, or PILOT_MODEL) to the
// webhook and serves its own UI build (web/dist of pilot-ui of the pinned
// version: make deps ui, or PILOT_UI).
func TestEngine(t *testing.T) {
	if testing.Short() {
		t.Skip("an engine build")
	}
	platform := filepath.Join("..", "..")
	model := filepath.Join(dep(t, "PILOT_MODEL", "pilot-model"), "src")
	dir := t.TempDir()
	bin := filepath.Join(dir, "fareline-engine")
	if out, err := exec.Command("reasonr-build", "-f", "components.yaml", "-o", bin).CombinedOutput(); err != nil {
		t.Fatalf("reasonr-build (make tools): %v\n%s", err, out)
	}
	// The production and the debugging configurations agree with the model —
	// the built engine checks it: the standard reasonrd does not know the webhook bus.
	// The UI build is /ui in the image and web/dist of pilot-ui here (make ui).
	dist := filepath.Join(dep(t, "PILOT_UI", "pilot-ui"), "web", "dist")
	if _, err := os.Stat(filepath.Join(dist, "index.html")); err != nil {
		t.Fatalf("no UI build: make ui (%v)", err)
	}
	for _, c := range []struct {
		name string
		test bool
	}{{"engine.yaml", false}, {"engine.dev.yaml", true}} {
		data, err := os.ReadFile(filepath.Join(platform, c.name))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, c.name)
		text := strings.Replace(string(data), "dir: /ui", "dir: "+dist, 1)
		text = strings.Replace(text, "/tmp/events.jsonl", filepath.Join(dir, "dev-events.jsonl"), 1)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		args := []string{"check", "--config", path}
		if c.test {
			args = append(args, "--test")
		}
		if out, err := exec.Command(bin, append(args, model)...).CombinedOutput(); err != nil {
			t.Fatalf("fareline-engine check %s: %v\n%s", c.name, err, out)
		}
	}
	// The debugging environment (compose.dev.yaml) is the same engine in
	// reasonrd dev on PostgreSQL: if REASONR_TEST_POSTGRES is set.
	if dsn := os.Getenv("REASONR_TEST_POSTGRES"); dsn != "" {
		dev(t, bin, filepath.Join(dir, "engine.dev.yaml"), model, pgSchema(t, dsn))
	}

	var mu sync.Mutex
	var types []string
	hook := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		types = append(types, r.Header.Get("ce-type"))
		mu.Unlock()
	}))
	defer hook.Close()
	addr := freeAddr(t)
	cfg := filepath.Join(dir, "engine.yaml")
	if err := os.WriteFile(cfg, []byte(fmt.Sprintf(`stores:
  main: { type: memory }
  audit: { type: memory }
state: main
events: audit
bus: { type: webhook, url: %q }
ingress:
  - { type: http, listen: %q, ui: { dir: %q } }
crypto:
  kms: { type: memory }
  forget_log: audit
`, hook.URL, addr, dist)), 0o644); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	cmd := exec.Command(bin, "--config", cfg, "--model", model, "--test")
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("fareline-engine:\n%s", log.String())
		}
	}()
	r1 := "00000000-0000-0000-0000-0000000000a1"
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		req, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/Region/"+r1+"/Add", strings.NewReader(region))
		req.Header.Set("Authorization", "Test role=admin")
		if resp, err := http.DefaultClient.Do(req); err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("Region.Add: %d %s", resp.StatusCode, body)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("fareline-engine did not start")
		}
	}
	// The engine serves its own UI build at /ui/.
	index, _ := os.ReadFile(filepath.Join(dist, "index.html"))
	resp, err := http.Get("http://" + addr + "/ui/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != string(index) {
		t.Fatalf("/ui/: %d, not the own build:\n%s", resp.StatusCode, body)
	}
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		mu.Lock()
		got := strings.Join(types, " ")
		mu.Unlock()
		if strings.Contains(got, "Region.added") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("Region.added did not reach the webhook: %q", got)
		}
	}
}

// region is the body of Region.Add, a command of the company administrator
// (the role admin) that publishes Region.added.
const region = `{"regionName":"Texas","regionCountry":"US","regionZone":"America/Chicago"}`

// pgSchema creates the test's own database schema and returns a DSN with it.
func pgSchema(t *testing.T, dsn string) string {
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("fareline_dev_%d", time.Now().UnixNano()%1e12)
	if _, err := conn.Exec(ctx, "create schema "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "drop schema "+schema+" cascade")
		_ = conn.Close(context.Background())
	})
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	return dsn + sep + "search_path=" + schema
}

// dep is the directory of the pilot repository name: the variable env (a
// checkout) or .deps/<name> of the version make deps checks out.
func dep(t *testing.T, env, name string) string {
	dir := os.Getenv(env)
	if dir == "" {
		dir = filepath.Join("..", "..", ".deps", name)
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("%s: %v (make deps)", name, err)
	}
	return dir
}

// dev starts the engine as compose.dev.yaml does — reasonrd dev with
// engine.dev.yaml on the database dsn — on a copy of the model project
// (reasonr.yaml and reasonr.lock: the auth module from the module cache):
// a model command passes, and after a model edit (an engine rebuild) its
// data is in the database.
func dev(t *testing.T, bin, cfg, model, dsn string) {
	project := filepath.Join(t.TempDir(), "model")
	if err := os.CopyFS(project, os.DirFS(filepath.Dir(model))); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(project, "src")
	addr := freeAddr(t)
	log := &syncLog{}
	cmd := exec.Command(bin, "dev", "--config", cfg, "--listen", addr, "--watch", "20ms", src)
	cmd.Env = append(os.Environ(), "REASONR_DSN="+dsn)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("fareline-engine dev:\n%s", log.String())
		}
	}()
	id := fmt.Sprintf("00000000-0000-0000-0000-%012d", time.Now().UnixNano()%1e12)
	call := func() (int, string) {
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			req, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/api/Region/"+id+"/Add", strings.NewReader(region))
			req.Header.Set("Authorization", "Test role=admin")
			if resp, err := http.DefaultClient.Do(req); err == nil {
				body, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				return resp.StatusCode, string(body)
			}
			if time.Now().After(deadline) {
				t.Fatal("fareline-engine dev did not start")
			}
		}
	}
	if code, body := call(); code != http.StatusOK {
		t.Fatalf("dev: %d %s", code, body)
	}
	f, err := os.OpenFile(filepath.Join(src, "contexts", "Geo", "model", "types.rr"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("\n# an edit\n")
	f.Close()
	for deadline := time.Now().Add(30 * time.Second); strings.Count(log.String(), "engine started") < 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the engine was not rebuilt after the model edit")
		}
	}
	if code, body := call(); code != http.StatusUnprocessableEntity || !strings.Contains(body, "alreadyExists") {
		t.Fatalf("after the rebuild: %d %s", code, body)
	}
}

// syncLog is the process output the test reads.
type syncLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *syncLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *syncLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func freeAddr(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}
