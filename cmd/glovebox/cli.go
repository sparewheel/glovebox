package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/sparewheel/glovebox/client"
	"github.com/sparewheel/glovebox/protocol"
)

const (
	dialTimeout    = 5 * time.Second
	commandTimeout = 30 * time.Second
)

var errUsage = errors.New("expected: ping, get KEY, set KEY VALUE, del KEY..., exists KEY...")
var errUnclosedQuote = errors.New("unclosed quote")

func runCLI(args []string) error {
	fs := flag.NewFlagSet("cli", flag.ExitOnError)
	addr := fs.String("addr", defaultAddr, "server address")

	fs.Parse(args)

	ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
	defer cancel()

	c, err := client.Dial(ctx, *addr)

	if err != nil {
		return err
	}

	defer c.Close()

	if fs.NArg() > 0 {
		return execute(c, fs.Args())
	}

	return interactive(c, *addr)
}

func interactive(c *client.Client, addr string) error {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, protocol.MaxFrame)

	for {
		fmt.Printf("%s> ", addr)

		if !in.Scan() {
			fmt.Println()

			return in.Err()
		}

		args, err := splitLine(in.Text())

		if err != nil {
			fmt.Println("error:", err)

			continue
		}

		if len(args) == 0 {
			continue
		}

		if name := strings.ToLower(args[0]); name == "exit" || name == "quit" {
			return nil
		}

		err = execute(c, args)

		if err == nil {
			continue
		}

		// A request error leaves the connection usable; anything else breaks it.
		var reqErr *client.Error

		if !errors.Is(err, errUsage) && !errors.As(err, &reqErr) {
			return err
		}

		fmt.Println("error:", err)
	}
}

/*
@splitLine splits a line into words the way a shell does:
whitespace separates words, "..." keeps spaces and understands \" \\ \n \t \r, '...' is taken literally, and "" is an empty word.
*/
func splitLine(line string) ([]string, error) {
	var (
		words  []string
		word   strings.Builder
		inWord bool
	)

	for i := 0; i < len(line); i++ {
		switch ch := line[i]; ch {
		case ' ', '\t':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}

		case '\'':
			end := strings.IndexByte(line[i+1:], '\'')

			if end < 0 {
				return nil, errUnclosedQuote
			}

			word.WriteString(line[i+1 : i+1+end])
			i += end + 1
			inWord = true

		case '"':
			end, err := readQuoted(line[i+1:], &word)

			if err != nil {
				return nil, err
			}

			i += end + 1
			inWord = true

		default:
			word.WriteByte(ch)
			inWord = true
		}
	}

	if inWord {
		words = append(words, word.String())
	}

	return words, nil
}

/*
@readQuoted writes the contents of a double-quoted string to w. s starts right after the opening quote;
the result is the index of the closing quote in s.
*/
func readQuoted(s string, w *strings.Builder) (int, error) {
	for i := 0; i < len(s); i++ {
		switch ch := s[i]; ch {
		case '"':
			return i, nil

		case '\\':
			i++

			if i == len(s) {
				return 0, errUnclosedQuote
			}

			switch s[i] {
			case '"', '\\':
				w.WriteByte(s[i])
			case 'n':
				w.WriteByte('\n')
			case 't':
				w.WriteByte('\t')
			case 'r':
				w.WriteByte('\r')
			default:
				return 0, fmt.Errorf("unknown escape \\%c", s[i])
			}

		default:
			w.WriteByte(ch)
		}
	}

	return 0, errUnclosedQuote
}

func execute(c *client.Client, args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()

	name, args := strings.ToLower(args[0]), args[1:]

	switch {
	case name == "ping" && len(args) == 0:
		if err := c.Ping(ctx); err != nil {
			return err
		}

		fmt.Println("PONG")

	case name == "get" && len(args) == 1:
		value, err := c.Get(ctx, args[0])

		if err != nil {
			return err
		}

		fmt.Printf("%s\n", value)

	case name == "set" && len(args) == 2:
		if err := c.Set(ctx, args[0], []byte(args[1])); err != nil {
			return err
		}

		fmt.Println("OK")

	case (name == "del" || name == "exists") && len(args) > 0:
		run := c.Exists

		if name == "del" {
			run = c.Del
		}

		n, err := run(ctx, args...)

		if err != nil {
			return err
		}

		fmt.Println(n)

	default:
		return errUsage
	}

	return nil
}
