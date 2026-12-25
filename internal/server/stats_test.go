package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sparewheel/glovebox/internal/engine"
)

func TestInfoAndMetrics(t *testing.T) {
	eng := engine.New(engine.NewStore(), engine.WithMaxMemory(1<<20, engine.EvictLRU))
	t.Cleanup(eng.Close)

	srv, addr := startServer(t, NewEngineHandler(eng), Config{Version: "test"})
	c := dialClient(t, addr)
	ctx := t.Context()

	if err := c.Set(ctx, "a", []byte("1")); err != nil {
		t.Fatal(err)
	}

	c.Get(ctx, "a")
	c.Get(ctx, "missing")     // NOT_FOUND is not an error
	c.HGet(ctx, "a", "field") // WRONG_TYPE is

	items, err := c.Info(ctx)

	if err != nil {
		t.Fatal(err)
	}

	info := make(map[string]string)

	for _, item := range items {
		info[item.Name] = item.Value
	}

	want := map[string]string{
		"version":          "test",
		"connections":      "1",
		"commands_total":   "5", // with INFO itself
		"errors_total":     "1",
		"keys":             "1",
		"memory_max_bytes": "1048576",
		"eviction":         "lru",
		"persistent":       "0",
	}

	for name, value := range want {
		if info[name] != value {
			t.Errorf("INFO %s: got %q, want %q", name, info[name], value)
		}
	}

	rec := httptest.NewRecorder()
	srv.MetricsHandler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("metrics: got status %d", rec.Code)
	}

	for _, line := range []string{
		`glovebox_build_info{version="test"} 1`,
		`glovebox_commands_total{command="GET"} 2`,
		"# TYPE glovebox_keys gauge",
		"glovebox_keys 1",
	} {
		if !strings.Contains(rec.Body.String(), line+"\n") {
			t.Errorf("no line %q in the metrics", line)
		}
	}
}

func TestListenMetrics(t *testing.T) {
	if ln, err := ListenMetrics("0.0.0.0:0", false); err == nil {
		ln.Close()
		t.Error("a public address was allowed")
	}

	ln, err := ListenMetrics("0.0.0.0:0", true)

	if err != nil {
		t.Fatal(err)
	}

	ln.Close()
}
