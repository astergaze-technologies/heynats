package natstest

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Nodes is a running cluster, in process or from an external binary.
type Nodes interface {
	URL(i int) string
	Stop(i int)
}

func (c *Cluster) URL(i int) string {
	return fmt.Sprintf("nats://%s:%d", c.opts[i].Host, c.opts[i].Port)
}

// StartNodes starts n clustered JetStream nodes from the nats-server binary
// in NATSTEST_SERVER_BIN when set, to test other NATS versions; else in process.
func StartNodes(t testing.TB, n int, conf string) Nodes {
	t.Helper()
	if bin := os.Getenv("NATSTEST_SERVER_BIN"); bin != "" {
		return startExternal(t, bin, n, conf)
	}
	return StartCluster(t, n, conf)
}

type external struct {
	urls  []string
	procs []*exec.Cmd
}

func (e *external) URL(i int) string { return e.urls[i] }

func (e *external) Stop(i int) {
	if p := e.procs[i]; p != nil {
		_ = p.Process.Kill()
		_ = p.Wait()
		e.procs[i] = nil
	}
}

// startExternal appends per-node settings to conf (later keys win) and runs
// one process per node.
func startExternal(t testing.TB, bin string, n int, conf string) *external {
	t.Helper()
	base, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	ports, routes := make([]int, n), make([]string, n)
	routePorts := make([]int, n)
	for i := range n {
		ports[i], routePorts[i] = freePort(t), freePort(t)
		routes[i] = fmt.Sprintf("%q", fmt.Sprintf("nats://127.0.0.1:%d", routePorts[i]))
	}
	e := &external{urls: make([]string, n), procs: make([]*exec.Cmd, n)}
	t.Cleanup(func() {
		for i := range e.procs {
			e.Stop(i)
		}
	})
	for i := range n {
		file := filepath.Join(dir, fmt.Sprintf("n%d.conf", i+1))
		cfg := fmt.Sprintf("%s\nserver_name: n%d\nhost: 127.0.0.1\nport: %d\nmonitor_port: 0\n"+
			"jetstream { store_dir: %q }\ncluster { name: test, listen: \"127.0.0.1:%d\", routes: [%s] }\n",
			base, i+1, ports[i], filepath.Join(dir, fmt.Sprintf("js%d", i+1)), routePorts[i], strings.Join(routes, ", "))
		if err := os.WriteFile(file, []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		log, err := os.Create(file + ".log")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = log.Close() })
		cmd := exec.Command(bin, "-c", file)
		cmd.Stdout, cmd.Stderr = log, log
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		e.procs[i] = cmd
		e.urls[i] = fmt.Sprintf("nats://127.0.0.1:%d", ports[i])
		if !listening(ports[i], 10*time.Second) {
			out, _ := os.ReadFile(file + ".log")
			t.Fatalf("node %d not ready:\n%s", i+1, out)
		}
	}
	return e
}

func listening(port int, wait time.Duration) bool {
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port)); err == nil {
			_ = c.Close()
			return true
		}
	}
	return false
}
