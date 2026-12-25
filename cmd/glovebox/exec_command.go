package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sparewheel/glovebox/client"
)

var (
	errRecorded   = errors.New("recorded")
	errSomeFailed = errors.New("some commands of the batch failed")
)

/*
exec joins the table here, not in its literal: runExec calls execute, which
reads commands, and a variable cannot depend on itself while it is being
initialized.
*/
func init() {
	commands = append(commands, cliCommand{"exec", "COMMAND [ARGS] [; COMMAND [ARGS]]...", runExec})
}

/*
@runExec runs commands separated by ";" as one atomic batch, see client.Exec,
and prints the result of each as the command would on its own. Each command
runs twice: first on a client that only records its request, then, once the
batch has run, on one that hands it its reply.
*/
func runExec(ctx context.Context, c *client.Client, args []string) error {
	cmds, err := splitCommands(args)

	if err != nil {
		return err
	}

	var reqs []client.Request

	recorder := client.Offline(func(req client.Request) (client.Reply, error) {
		reqs = append(reqs, req)

		return client.Reply{}, errRecorded
	})

	for i, words := range cmds {
		if name := strings.ToLower(words[0]); name == "exec" || name == "subscribe" {
			return fmt.Errorf("%w: command %d: %s cannot be part of exec", errBadArg, i+1, name)
		}

		before := len(reqs)
		err := execute(recorder, words)

		switch {
		case err != nil && !errors.Is(err, errRecorded):
			// Not errUsage: execute would replace the message with the usage of exec.
			return fmt.Errorf("%w: command %d: %v", errBadArg, i+1, err)
		case len(reqs) != before+1:
			return fmt.Errorf("command %d made %d requests, want 1", i+1, len(reqs)-before)
		}
	}

	replies, err := c.Exec(ctx, reqs...)

	if err != nil {
		return err
	}

	next := 0

	player := client.Offline(func(client.Request) (client.Reply, error) {
		reply := replies[next]
		next++

		return reply, nil
	})

	// A failed command does not stop the others: the batch has run whole.
	failed := 0

	for _, words := range cmds {
		if err := execute(player, words); err != nil {
			fmt.Fprintln(stdout, "error:", err)
			failed++
		}
	}

	if failed > 0 {
		return fmt.Errorf("%w: %d of %d", errSomeFailed, failed, len(cmds))
	}

	return nil
}

/*
@splitCommands splits words at each word ";". An empty command is a usage
error.
*/
func splitCommands(words []string) ([][]string, error) {
	var cmds [][]string

	for {
		end := slices.Index(words, ";")

		if end < 0 {
			end = len(words)
		}

		if end == 0 {
			return nil, errUsage
		}

		cmds = append(cmds, words[:end])

		if end == len(words) {
			return cmds, nil
		}

		words = words[end+1:]
	}
}
