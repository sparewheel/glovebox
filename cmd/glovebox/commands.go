package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/sparewheel/glovebox/client"
)

var (
	errUsage     = errors.New("usage")
	errBadArg    = errors.New("bad argument")
	errNotStored = errors.New("not stored: the key exists")
)

/*
cliCommand is one command of glovebox cli. run returns errUsage when the
arguments do not fit.
*/
type cliCommand struct {
	name string
	args string
	run  func(ctx context.Context, c *client.Client, args []string) error
}

/*
commands lists the CLI commands in the order the help shows them.
*/
var commands = []cliCommand{
	{"ping", "", runPing},
	{"get", "KEY", runGet},
	{"set", "KEY VALUE [ttl DURATION] [nx]", runSet},
	{"del", "KEY...", runDel},
	{"exists", "KEY...", runExists},
	{"expire", "KEY DURATION", runExpire},
	{"ttl", "KEY", runTTL},
	{"persist", "KEY", runPersist},
	{"incr", "KEY [BY]", runIncr},
	{"decr", "KEY [BY]", runDecr},
}

func execute(c *client.Client, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()

	name := strings.ToLower(args[0])

	for _, cmd := range commands {
		if cmd.name != name {
			continue
		}

		err := cmd.run(ctx, c, args[1:])

		if errors.Is(err, errUsage) {
			return fmt.Errorf("%w: %s", errUsage, strings.TrimSpace(cmd.name+" "+cmd.args))
		}

		return err
	}

	return fmt.Errorf("%w: unknown command %q; commands: %s", errUsage, args[0], commandNames())
}

/*
@recoverable reports whether an interactive session can go on after err: the
command was wrong or the server refused it, but the connection is fine.
*/
func recoverable(err error) bool {
	var reqErr *client.Error

	return errors.Is(err, errUsage) ||
		errors.Is(err, errBadArg) ||
		errors.Is(err, errNotStored) ||
		errors.As(err, &reqErr)
}

/*
@commandHelp lists the commands with their arguments, one per line.
*/
func commandHelp() string {
	var b strings.Builder

	for _, cmd := range commands {
		fmt.Fprintf(&b, "  %s\n", strings.TrimSpace(fmt.Sprintf("%-8s %s", cmd.name, cmd.args)))
	}

	return b.String()
}

func commandNames() string {
	names := make([]string, len(commands))

	for i, cmd := range commands {
		names[i] = cmd.name
	}

	return strings.Join(names, ", ")
}

func runPing(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 0 {
		return errUsage
	}

	if err := c.Ping(ctx); err != nil {
		return err
	}

	fmt.Println("PONG")

	return nil
}

func runGet(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 1 {
		return errUsage
	}

	value, err := c.Get(ctx, args[0])

	if err != nil {
		return err
	}

	fmt.Printf("%s\n", value)

	return nil
}

/*
@runSet with nx reports an existing key as errNotStored, so a script can tell
by the exit code.
*/
func runSet(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 2 {
		return errUsage
	}

	key, value, rest := args[0], []byte(args[1]), args[2:]

	var (
		opts []client.SetOption
		nx   bool
	)

	for len(rest) > 0 {
		switch strings.ToLower(rest[0]) {
		case "ttl":
			if len(rest) < 2 {
				return errUsage
			}

			ttl, err := parseDuration(rest[1])

			if err != nil {
				return err
			}

			opts = append(opts, client.WithTTL(ttl))
			rest = rest[2:]

		case "nx":
			nx = true
			rest = rest[1:]

		default:
			return errUsage
		}
	}

	if !nx {
		if err := c.Set(ctx, key, value, opts...); err != nil {
			return err
		}

		fmt.Println("OK")

		return nil
	}

	stored, err := c.SetNX(ctx, key, value, opts...)

	if err != nil {
		return err
	}

	if !stored {
		return errNotStored
	}

	fmt.Println("OK")

	return nil
}

func runDel(ctx context.Context, c *client.Client, args []string) error {
	return printCount(ctx, args, c.Del)
}

func runExists(ctx context.Context, c *client.Client, args []string) error {
	return printCount(ctx, args, c.Exists)
}

func printCount(ctx context.Context, keys []string, run func(context.Context, ...string) (int, error)) error {
	if len(keys) == 0 {
		return errUsage
	}

	n, err := run(ctx, keys...)

	if err != nil {
		return err
	}

	fmt.Println(n)

	return nil
}

func runExpire(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 2 {
		return errUsage
	}

	ttl, err := parseDuration(args[1])

	if err != nil {
		return err
	}

	found, err := c.Expire(ctx, args[0], ttl)

	if err != nil {
		return err
	}

	printFlag(found)

	return nil
}

func runTTL(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 1 {
		return errUsage
	}

	ttl, err := c.TTL(ctx, args[0])

	if err != nil {
		return err
	}

	if ttl == client.NoTTL {
		fmt.Println("no ttl")
	} else {
		fmt.Println(ttl)
	}

	return nil
}

func runPersist(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 1 {
		return errUsage
	}

	removed, err := c.Persist(ctx, args[0])

	if err != nil {
		return err
	}

	printFlag(removed)

	return nil
}

func runIncr(ctx context.Context, c *client.Client, args []string) error {
	return runIncrBy(ctx, c, args, 1)
}

func runDecr(ctx context.Context, c *client.Client, args []string) error {
	return runIncrBy(ctx, c, args, -1)
}

/*
@runIncrBy adds sign * BY, where BY defaults to 1.
*/
func runIncrBy(ctx context.Context, c *client.Client, args []string, sign int64) error {
	if len(args) < 1 || len(args) > 2 {
		return errUsage
	}

	by := int64(1)

	if len(args) == 2 {
		n, err := strconv.ParseInt(args[1], 10, 64)

		if err != nil {
			return fmt.Errorf("%w: %v", errBadArg, err)
		}

		by = n
	}

	// -math.MinInt64 does not fit into int64.
	if sign < 0 && by == math.MinInt64 {
		return fmt.Errorf("%w: cannot decrement by %d", errBadArg, by)
	}

	n, err := c.IncrBy(ctx, args[0], sign*by)

	if err != nil {
		return err
	}

	fmt.Println(n)

	return nil
}

/*
@parseDuration accepts Go durations: 10s, 1h30m, 250ms.
*/
func parseDuration(s string) (time.Duration, error) {
	d, err := time.ParseDuration(s)

	if err != nil {
		return 0, fmt.Errorf("%w: %v", errBadArg, err)
	}

	return d, nil
}

func printFlag(ok bool) {
	if ok {
		fmt.Println(1)
	} else {
		fmt.Println(0)
	}
}
