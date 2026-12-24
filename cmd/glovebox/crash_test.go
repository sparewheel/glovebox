package main

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sparewheel/glovebox/client"
)

/*
serverEnv makes the test binary act as glovebox server: TestMain runs the
server with the arguments in it, one per line, instead of the tests.
*/
const serverEnv = "GLOVEBOX_TEST_SERVER"

var listening = regexp.MustCompile(`listening addr=(\S+)`)

func TestMain(m *testing.M) {
	if args, ok := os.LookupEnv(serverEnv); ok {
		if err := runServer(strings.Split(args, "\n")); err != nil {
			fmt.Fprintln(os.Stderr, "glovebox:", err)
			os.Exit(1)
		}

		os.Exit(0)
	}

	os.Exit(m.Run())
}

/*
serverProcess is a glovebox server running in a process of its own, so a test
can kill it as hard as a crash would.
*/
type serverProcess struct {
	cmd    *exec.Cmd
	addr   string
	log    *logWriter
	exited chan struct{}
}

/*
logWriter keeps what the server writes to stderr and passes on the address it
listens on. The log package writes every line in one call.
*/
type logWriter struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	addr chan string
}

func (w *logWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.buf.Write(p)

	if m := listening.FindSubmatch(p); m != nil {
		select {
		case w.addr <- string(m[1]):
		default:
		}
	}

	return len(p), nil
}

func (w *logWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buf.String()
}

func startServer(t *testing.T, dir string) *serverProcess {
	t.Helper()

	args := []string{"-addr", "127.0.0.1:0", "-fsync", "always", "-dir", dir}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), serverEnv+"="+strings.Join(args, "\n"))

	p := &serverProcess{
		cmd:    cmd,
		log:    &logWriter{addr: make(chan string, 1)},
		exited: make(chan struct{}),
	}

	cmd.Stderr = p.log

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	go func() {
		cmd.Wait()
		close(p.exited)
	}()

	t.Cleanup(func() {
		cmd.Process.Kill()
		<-p.exited
	})

	select {
	case p.addr = <-p.log.addr:
		return p
	case <-p.exited:
		t.Fatalf("the server exited:\n%s", p.log)
	case <-time.After(10 * time.Second):
		t.Fatalf("the server did not start:\n%s", p.log)
	}

	return nil
}

func (p *serverProcess) kill(t *testing.T) {
	t.Helper()

	if err := p.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}

	<-p.exited
}

/*
@writeUntilKilled writes keys over several connections, kills the server at a
random moment and returns the keys whose writes the server acknowledged.
*/
func writeUntilKilled(t *testing.T, p *serverProcess, prefix string) []string {
	t.Helper()

	const writers = 8

	var (
		mu    sync.Mutex
		acked []string
		wg    sync.WaitGroup
	)

	for w := range writers {
		c, err := client.Dial(t.Context(), p.addr)

		if err != nil {
			t.Fatal(err)
		}

		defer c.Close()

		wg.Go(func() {
			for i := 0; ; i++ {
				key := fmt.Sprintf("%s-%d-%d", prefix, w, i)

				if err := c.Set(context.Background(), key, []byte(key)); err != nil {
					return
				}

				mu.Lock()
				acked = append(acked, key)
				mu.Unlock()
			}
		})
	}

	time.Sleep(time.Duration(100+rand.IntN(200)) * time.Millisecond)
	p.kill(t)
	wg.Wait()

	return acked
}

func checkKeys(t *testing.T, addr string, keys []string) {
	t.Helper()

	c, err := client.Dial(t.Context(), addr)

	if err != nil {
		t.Fatal(err)
	}

	defer c.Close()

	for _, key := range keys {
		if value, err := c.Get(t.Context(), key); err != nil || string(value) != key {
			t.Fatalf("%s: got %q, %v; the server had acknowledged it", key, value, err)
		}
	}
}

/*
@tearJournal leaves half a record at the end of the newest journal, as a crash
in the middle of a write can. A kill does not cut a write of a few kilobytes
short, so the journal ended in a whole record before this.
*/
func tearJournal(t *testing.T, dir string) {
	t.Helper()

	journals, err := filepath.Glob(filepath.Join(dir, "journal-*.log"))

	if err != nil || len(journals) == 0 {
		t.Fatalf("journals: %v, %v", journals, err)
	}

	slices.Sort(journals)

	f, err := os.OpenFile(journals[len(journals)-1], os.O_WRONLY|os.O_APPEND, 0)

	if err != nil {
		t.Fatal(err)
	}

	defer f.Close()

	if _, err := f.Write([]byte{0, 0, 0, 64, 1, 2, 3}); err != nil {
		t.Fatal(err)
	}
}

/*
@TestCrashKeepsAcknowledgedWrites is the promise of -fsync always: after
kill -9 every acknowledged write is on the disk, and a journal that ends in
half a record does not stop the server from starting.
*/
func TestCrashKeepsAcknowledgedWrites(t *testing.T) {
	if testing.Short() {
		t.Skip("starts and kills server processes")
	}

	dir := t.TempDir()

	var acked []string

	for round := range 3 {
		p := startServer(t, dir)

		if round > 0 && !strings.Contains(p.log.String(), "torn end") {
			t.Fatalf("round %d: the server did not report the torn journal:\n%s", round, p.log)
		}

		checkKeys(t, p.addr, acked)
		acked = append(acked, writeUntilKilled(t, p, fmt.Sprint("r", round))...)
		tearJournal(t, dir)
	}

	p := startServer(t, dir)
	checkKeys(t, p.addr, acked)

	if len(acked) == 0 {
		t.Fatal("the server acknowledged no write")
	}

	t.Logf("%d acknowledged writes survived 3 crashes", len(acked))
}
