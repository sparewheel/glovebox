package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/sparewheel/glovebox/client"
	"github.com/sparewheel/glovebox/internal/engine"
	"github.com/sparewheel/glovebox/internal/server"
	"github.com/sparewheel/glovebox/protocol"
)

/*
@dialTestServer starts a server in this process and returns a client of it.
*/
func dialTestServer(t *testing.T) *client.Client {
	t.Helper()

	eng := engine.New(engine.NewStore())
	t.Cleanup(eng.Close)

	ln, err := server.Listen("127.0.0.1:0")

	if err != nil {
		t.Fatal(err)
	}

	srv := server.New(server.NewEngineHandler(eng), server.Config{Logger: slog.New(slog.DiscardHandler)})

	go srv.Serve(ln)

	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		srv.Shutdown(ctx)
	})

	c, err := client.Dial(t.Context(), ln.Addr().String())

	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { c.Close() })

	return c
}

/*
@captureOutput sends what the commands print to the returned buffer until the
test ends.
*/
func captureOutput(t *testing.T) *bytes.Buffer {
	var out bytes.Buffer

	stdout = &out
	t.Cleanup(func() { stdout = os.Stdout })

	return &out
}

func TestCollectionCommands(t *testing.T) {
	c := dialTestServer(t)
	out := captureOutput(t)

	tests := []struct {
		line, want string
	}{
		{`hset h a 1 b 2`, "2\n"},
		{`hget h a`, "1\n"},
		{`hincrby h a 9`, "10\n"},
		{`hgetall h`, "a\t10\nb\t2\n"},
		{`hdel h b x`, "1\n"},
		{`hlen h`, "1\n"},
		{`rpush l a b c`, "3\n"},
		{`lpush l z`, "4\n"},
		{`lrange l 0 -1`, "z\na\nb\nc\n"},
		{`ltrim l 1 -1`, "OK\n"},
		{`lpop l`, "a\n"},
		{`rpop l 5`, "c\nb\n"},
		{`llen l`, "0\n"},
		{`sadd s b a b`, "2\n"},
		{`sismember s a`, "1\n"},
		{`smembers s`, "a\nb\n"},
		{`srem s a`, "1\n"},
		{`scard s`, "1\n"},
		{`zadd z 1 a 2 b 3 c`, "3\n"},
		{`zincrby z 10 a`, "11\n"},
		{`zscore z b`, "2\n"},
		{`zrank z b`, "0\n"},
		{`zrevrank z b`, "2\n"},
		{`zrange z 0 -1`, "b\t2\nc\t3\na\t11\n"},
		{`zrange z 0 0 rev`, "a\t11\n"},
		{`zrangebyscore z (2 +inf`, "c\t3\na\t11\n"},
		{`zrangebyscore z -inf inf rev limit 1 1`, "c\t3\n"},
		{`zrem z a`, "1\n"},
		{`zcard z`, "2\n"},
		{`type z`, "zset\n"},
		{`scan 0 count 1024 type set`, "0\ns\n"},
	}

	for _, tt := range tests {
		args, err := splitLine(tt.line)

		if err != nil {
			t.Fatal(err)
		}

		out.Reset()

		if err := execute(c, args); err != nil {
			t.Fatalf("%s: %v", tt.line, err)
		}

		if out.String() != tt.want {
			t.Errorf("%s: got %q, want %q", tt.line, out.String(), tt.want)
		}
	}
}

func TestCollectionCommandErrors(t *testing.T) {
	c := dialTestServer(t)
	captureOutput(t)

	tests := []struct {
		line string
		want error
	}{
		{`hset h a`, errUsage},
		{`hset h a 1 b`, errUsage},
		{`hincrby h a x`, errBadArg},
		{`lpop l x`, errBadArg},
		{`lrange l 0`, errUsage},
		{`zrange z 0 -1 backwards`, errUsage},
		{`zadd z one a`, errBadArg},
		{`zadd z nan a`, errBadArg},
		{`zrangebyscore z 0 1 limit 1`, errUsage},
		{`zrangebyscore z (x 1`, errBadArg},
		{`scan x`, errBadArg},
		{`scan 0 match`, errUsage},
		{`scan 0 sort asc`, errUsage},
	}

	for _, tt := range tests {
		args, err := splitLine(tt.line)

		if err != nil {
			t.Fatal(err)
		}

		if err := execute(c, args); !errors.Is(err, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.line, err, tt.want)
		}
	}

	if err := execute(c, []string{"sadd", "s", "m"}); err != nil {
		t.Fatal(err)
	}

	// The server refuses, but the session can go on.
	err := execute(c, []string{"lpush", "s", "v"})

	var reqErr *client.Error

	if !errors.As(err, &reqErr) || reqErr.Status != protocol.StatusWrongType || !recoverable(err) {
		t.Fatalf("lpush to a set: got %v", err)
	}
}

func TestCommandNames(t *testing.T) {
	seen := map[string]bool{}

	for _, cmd := range commands {
		if seen[cmd.name] {
			t.Errorf("two commands are named %s", cmd.name)
		}

		seen[cmd.name] = true
	}
}
