package main

import (
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/sparewheel/glovebox/client"
)

/*
runFunc runs one CLI command, see cliCommand.
*/
type runFunc = func(ctx context.Context, c *client.Client, args []string) error

func runType(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 1 {
		return errUsage
	}

	kind, err := c.Type(ctx, args[0])

	if err != nil {
		return err
	}

	fmt.Fprintln(stdout, kind)

	return nil
}

/*
@runScan prints the cursor for the next call, then the keys, one per line.
*/
func runScan(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 1 {
		return errUsage
	}

	cursor, err := strconv.ParseUint(args[0], 10, 64)

	if err != nil {
		return badArg(err)
	}

	var opts client.ScanOptions

	for rest := args[1:]; len(rest) > 0; rest = rest[2:] {
		if len(rest) < 2 {
			return errUsage
		}

		switch strings.ToLower(rest[0]) {
		case "match":
			opts.Match = rest[1]
		case "type":
			opts.Kind = rest[1]
		case "count":
			if opts.Count, err = strconv.Atoi(rest[1]); err != nil {
				return badArg(err)
			}
		default:
			return errUsage
		}
	}

	keys, next, err := c.Scan(ctx, cursor, opts)

	if err != nil {
		return err
	}

	fmt.Fprintln(stdout, next)
	printStrings(keys)

	return nil
}

func runHSet(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 3 || len(args)%2 == 0 {
		return errUsage
	}

	fields := make([]client.FieldValue, 0, len(args)/2)

	for i := 1; i < len(args); i += 2 {
		fields = append(fields, client.FieldValue{Field: args[i], Value: []byte(args[i+1])})
	}

	return printNumber(c.HSet(ctx, args[0], fields...))
}

func runHGet(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 2 {
		return errUsage
	}

	value, err := c.HGet(ctx, args[0], args[1])

	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "%s\n", value)

	return nil
}

/*
@runHGetAll prints the fields sorted, each with its value after a tab.
*/
func runHGetAll(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 1 {
		return errUsage
	}

	fields, err := c.HGetAll(ctx, args[0])

	if err != nil {
		return err
	}

	for _, field := range slices.Sorted(maps.Keys(fields)) {
		fmt.Fprintf(stdout, "%s\t%s\n", field, fields[field])
	}

	return nil
}

func runHIncrBy(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 3 {
		return errUsage
	}

	by, err := parseInt(args[2])

	if err != nil {
		return err
	}

	n, err := c.HIncrBy(ctx, args[0], args[1], by)

	if err != nil {
		return err
	}

	fmt.Fprintln(stdout, n)

	return nil
}

func runPush(head bool) runFunc {
	return func(ctx context.Context, c *client.Client, args []string) error {
		if len(args) < 2 {
			return errUsage
		}

		values := make([][]byte, len(args)-1)

		for i, v := range args[1:] {
			values[i] = []byte(v)
		}

		if head {
			return printNumber(c.LPush(ctx, args[0], values...))
		}

		return printNumber(c.RPush(ctx, args[0], values...))
	}
}

/*
@runPop takes one value unless COUNT says otherwise, and prints the values one
per line.
*/
func runPop(head bool) runFunc {
	return func(ctx context.Context, c *client.Client, args []string) error {
		if len(args) < 1 || len(args) > 2 {
			return errUsage
		}

		count := 1

		if len(args) == 2 {
			n, err := strconv.Atoi(args[1])

			if err != nil {
				return badArg(err)
			}

			count = n
		}

		pop := c.RPop

		if head {
			pop = c.LPop
		}

		values, err := pop(ctx, args[0], count)

		if err != nil {
			return err
		}

		printValues(values)

		return nil
	}
}

func runLRange(ctx context.Context, c *client.Client, args []string) error {
	key, start, stop, err := rangeArgs(args)

	if err != nil {
		return err
	}

	values, err := c.LRange(ctx, key, start, stop)

	if err != nil {
		return err
	}

	printValues(values)

	return nil
}

func runLTrim(ctx context.Context, c *client.Client, args []string) error {
	key, start, stop, err := rangeArgs(args)

	if err != nil {
		return err
	}

	if err := c.LTrim(ctx, key, start, stop); err != nil {
		return err
	}

	fmt.Fprintln(stdout, "OK")

	return nil
}

func runSIsMember(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 2 {
		return errUsage
	}

	found, err := c.SIsMember(ctx, args[0], args[1])

	if err != nil {
		return err
	}

	printFlag(found)

	return nil
}

/*
@runSMembers prints the members sorted, one per line.
*/
func runSMembers(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 1 {
		return errUsage
	}

	members, err := c.SMembers(ctx, args[0])

	if err != nil {
		return err
	}

	slices.Sort(members)
	printStrings(members)

	return nil
}

/*
@runZAdd takes scores before members, as in Redis.
*/
func runZAdd(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 3 || len(args)%2 == 0 {
		return errUsage
	}

	members := make([]client.ScoredMember, 0, len(args)/2)

	for i := 1; i < len(args); i += 2 {
		score, err := parseScore(args[i])

		if err != nil {
			return err
		}

		members = append(members, client.ScoredMember{Member: args[i+1], Score: score})
	}

	return printNumber(c.ZAdd(ctx, args[0], members...))
}

func runZScore(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 2 {
		return errUsage
	}

	score, err := c.ZScore(ctx, args[0], args[1])

	if err != nil {
		return err
	}

	fmt.Fprintln(stdout, formatScore(score))

	return nil
}

func runZIncrBy(ctx context.Context, c *client.Client, args []string) error {
	if len(args) != 3 {
		return errUsage
	}

	by, err := parseScore(args[1])

	if err != nil {
		return err
	}

	score, err := c.ZIncrBy(ctx, args[0], args[2], by)

	if err != nil {
		return err
	}

	fmt.Fprintln(stdout, formatScore(score))

	return nil
}

func runZRank(rev bool) runFunc {
	return func(ctx context.Context, c *client.Client, args []string) error {
		if len(args) != 2 {
			return errUsage
		}

		if rev {
			return printNumber(c.ZRevRank(ctx, args[0], args[1]))
		}

		return printNumber(c.ZRank(ctx, args[0], args[1]))
	}
}

func runZRange(ctx context.Context, c *client.Client, args []string) error {
	rev := len(args) == 4 && strings.EqualFold(args[3], "rev")

	if rev {
		args = args[:3]
	}

	key, start, stop, err := rangeArgs(args)

	if err != nil {
		return err
	}

	zrange := c.ZRange

	if rev {
		zrange = c.ZRevRange
	}

	members, err := zrange(ctx, key, start, stop)

	if err != nil {
		return err
	}

	printScored(members)

	return nil
}

/*
@runZRangeByScore reads bounds such as 1, (1 for an exclusive one, -inf and
+inf.
*/
func runZRangeByScore(ctx context.Context, c *client.Client, args []string) error {
	if len(args) < 3 {
		return errUsage
	}

	var (
		r   client.ScoreRange
		err error
	)

	if r.Min, r.MinExclusive, err = parseBound(args[1]); err != nil {
		return err
	}

	if r.Max, r.MaxExclusive, err = parseBound(args[2]); err != nil {
		return err
	}

	for rest := args[3:]; len(rest) > 0; {
		switch strings.ToLower(rest[0]) {
		case "rev":
			r.Rev = true
			rest = rest[1:]

		case "limit":
			if len(rest) < 3 {
				return errUsage
			}

			if r.Offset, err = strconv.Atoi(rest[1]); err != nil {
				return badArg(err)
			}

			if r.Count, err = strconv.Atoi(rest[2]); err != nil {
				return badArg(err)
			}

			rest = rest[3:]

		default:
			return errUsage
		}
	}

	members, err := c.ZRangeByScore(ctx, args[0], r)

	if err != nil {
		return err
	}

	printScored(members)

	return nil
}

/*
@keyCount makes a command that takes only a key and prints a number, such as
hlen.
*/
func keyCount(run func(*client.Client, context.Context, string) (int, error)) runFunc {
	return func(ctx context.Context, c *client.Client, args []string) error {
		if len(args) != 1 {
			return errUsage
		}

		return printNumber(run(c, ctx, args[0]))
	}
}

/*
@keyItems makes a command that takes a key and some fields or members and
prints a number, such as sadd.
*/
func keyItems(run func(*client.Client, context.Context, string, ...string) (int, error)) runFunc {
	return func(ctx context.Context, c *client.Client, args []string) error {
		if len(args) < 2 {
			return errUsage
		}

		return printNumber(run(c, ctx, args[0], args[1:]...))
	}
}

/*
@rangeArgs reads KEY START STOP.
*/
func rangeArgs(args []string) (key string, start, stop int64, err error) {
	if len(args) != 3 {
		return "", 0, 0, errUsage
	}

	if start, err = parseInt(args[1]); err != nil {
		return "", 0, 0, err
	}

	if stop, err = parseInt(args[2]); err != nil {
		return "", 0, 0, err
	}

	return args[0], start, stop, nil
}

func parseInt(s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)

	if err != nil {
		return 0, badArg(err)
	}

	return n, nil
}

/*
@parseScore accepts what strconv.ParseFloat does, inf included, but not NaN.
*/
func parseScore(s string) (float64, error) {
	f, err := strconv.ParseFloat(s, 64)

	if err != nil {
		return 0, badArg(err)
	}

	if math.IsNaN(f) {
		return 0, fmt.Errorf("%w: a score must be a number", errBadArg)
	}

	return f, nil
}

/*
@parseBound reads a score, exclusive if it starts with "(".
*/
func parseBound(s string) (score float64, exclusive bool, err error) {
	if rest, ok := strings.CutPrefix(s, "("); ok {
		s, exclusive = rest, true
	}

	score, err = parseScore(s)

	return score, exclusive, err
}

func formatScore(f float64) string {
	return strconv.FormatFloat(f, 'g', -1, 64)
}

func badArg(err error) error {
	return fmt.Errorf("%w: %v", errBadArg, err)
}

func printNumber(n int, err error) error {
	if err != nil {
		return err
	}

	fmt.Fprintln(stdout, n)

	return nil
}

func printValues(values [][]byte) {
	for _, v := range values {
		fmt.Fprintf(stdout, "%s\n", v)
	}
}

func printStrings(items []string) {
	for _, item := range items {
		fmt.Fprintln(stdout, item)
	}
}

/*
@printScored prints each member with its score after a tab.
*/
func printScored(members []client.ScoredMember) {
	for _, m := range members {
		fmt.Fprintf(stdout, "%s\t%s\n", m.Member, formatScore(m.Score))
	}
}
