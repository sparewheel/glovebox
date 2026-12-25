package main

import (
	"errors"
	"testing"

	"github.com/sparewheel/glovebox/client"
	"github.com/sparewheel/glovebox/protocol"
)

func TestExecCommand(t *testing.T) {
	c := dialTestServer(t)
	out := captureOutput(t)

	run := func(line string) error {
		t.Helper()

		args, err := splitLine(line)

		if err != nil {
			t.Fatal(err)
		}

		out.Reset()

		return execute(c, args)
	}

	if err := run(`set s x`); err != nil {
		t.Fatal(err)
	}

	err := run(`exec set a 1 ; incr n 5 ; lpush s v ; get a ; set a 2 nx`)

	if !errors.Is(err, errSomeFailed) || !recoverable(err) {
		t.Fatalf("a batch with failed commands: got %v", err)
	}

	want := "OK\n5\nerror: the key holds another type of value\n1\nerror: not stored: the key exists\n"

	if out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}

	if err := run(`exec get a ; ping`); err != nil || out.String() != "1\nPONG\n" {
		t.Fatalf("a batch that works: got %q, %v", out.String(), err)
	}

	// None of these runs anything.
	for _, line := range []string{
		`exec`,
		`exec set b 1 ;`,
		`exec set b 1 ; ; get b`,
		`exec set b 1 ; get`,
		`exec set b 1 ; nosuch`,
		`exec set b 1 ; subscribe c`,
		`exec set b 1 ; exec ping`,
		`exec set b 1 ; publish c m`,
	} {
		var reqErr *client.Error

		if err := run(line); !recoverable(err) || (errors.As(err, &reqErr) && reqErr.Status != protocol.StatusBadRequest) {
			t.Errorf("%s: got %v", line, err)
		}
	}

	if n, err := c.Exists(t.Context(), "b"); err != nil || n != 0 {
		t.Fatalf("a refused batch changed something: %d, %v", n, err)
	}
}
