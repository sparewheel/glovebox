package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"

	"github.com/sparewheel/glovebox/client"
)

func runPublish(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 2 {
		return errUsage
	}

	n, err := c.Publish(ctx, args[0], []byte(args[1]))

	if err != nil {
		return err
	}

	fmt.Fprintln(stdout, n)

	return nil
}

/*
@runSubscribe prints messages until Ctrl+C, which ends the subscription but
not the program. Unlike the other commands, it has no time limit.
*/
func runSubscribe(_ context.Context, c *client.Client, args []string) error {
	if len(args) == 0 {
		return errUsage
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	return subscribe(ctx, c.Addr(), args)
}

/*
@subscribe prints the messages of channels as CHANNEL<TAB>MESSAGE lines until
ctx ends. They come on a connection of their own.
*/
func subscribe(ctx context.Context, addr string, channels []string) error {
	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	sub, err := client.DialSubscriber(dialCtx, addr, channels...)
	cancel()

	if err != nil {
		if ctx.Err() != nil {
			return nil // Ctrl+C while connecting
		}

		return err
	}

	defer sub.Close()

	fmt.Fprintf(os.Stderr, "subscribed to %s; Ctrl+C to stop\n", strings.Join(channels, ", "))

	for {
		select {
		case m, ok := <-sub.Messages():
			if !ok {
				return sub.Err()
			}

			fmt.Fprintf(stdout, "%s\t%s\n", m.Channel, m.Payload)

		case <-ctx.Done():
			return nil
		}
	}
}
