package engine

import (
	"cmp"
	"iter"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type pair struct {
	member string
	score  float64
}

func collectPairs(seq iter.Seq2[string, float64]) []pair {
	var out []pair

	for member, score := range seq {
		out = append(out, pair{member, score})
	}

	return out
}

func sortedPairs(model map[string]float64) []pair {
	out := make([]pair, 0, len(model))

	for member, score := range model {
		out = append(out, pair{member, score})
	}

	slices.SortFunc(out, func(a, b pair) int {
		if c := cmp.Compare(a.score, b.score); c != 0 {
			return c
		}

		return strings.Compare(a.member, b.member)
	})

	return out
}

func randomScore(rng *rand.Rand) float64 {
	switch rng.IntN(20) {
	case 0:
		return math.Inf(-1)
	case 1:
		return math.Inf(1)
	}

	// Halves from -10 to 10: few enough values for many equal scores.
	return float64(rng.IntN(41)-20) / 2
}

func randomRange(rng *rand.Rand) scoreRange {
	lo, hi := randomScore(rng), randomScore(rng)

	return scoreRange{
		min:     min(lo, hi),
		max:     max(lo, hi),
		minExcl: rng.IntN(2) == 0,
		maxExcl: rng.IntN(2) == 0,
	}
}

/*
@checkLinks checks the skiplist itself: the back links, the tail, the levels
in use and the span of every link, including the links to nothing.
*/
func checkLinks(t *testing.T, z *zset) {
	t.Helper()

	ranks := map[*znode]int{z.head: 0}

	var prev *znode

	for n := z.head.next[0].node; n != nil; n = n.next[0].node {
		ranks[n] = len(ranks)

		if n.back != prev {
			t.Fatalf("%q: wrong back link", n.member)
		}

		prev = n
	}

	if z.tail != prev {
		t.Fatal("wrong tail")
	}

	if z.length != len(ranks)-1 || z.length != len(z.scores) {
		t.Fatalf("length %d, %d nodes, %d scores", z.length, len(ranks)-1, len(z.scores))
	}

	if z.level > 1 && z.head.next[z.level-1].node == nil {
		t.Fatalf("level %d is empty", z.level-1)
	}

	for lvl := z.level; lvl < zsetMaxLevel; lvl++ {
		if z.head.next[lvl].node != nil {
			t.Fatalf("level %d is in use above level %d", lvl, z.level)
		}
	}

	for lvl := range z.level {
		x := z.head

		for x.next[lvl].node != nil {
			next := x.next[lvl].node

			if got, want := x.next[lvl].span, ranks[next]-ranks[x]; got != want {
				t.Fatalf("level %d: span %d from rank %d, want %d", lvl, got, ranks[x], want)
			}

			x = next
		}

		if got, want := x.next[lvl].span, z.length-ranks[x]; got != want {
			t.Fatalf("level %d: span %d to the end from rank %d, want %d", lvl, got, ranks[x], want)
		}
	}
}

/*
@checkZset compares z with model: every member, score and rank, and one
random range by rank and by score in both directions.
*/
func checkZset(t *testing.T, z *zset, model map[string]float64, rng *rand.Rand) {
	t.Helper()

	checkLinks(t, z)

	want := sortedPairs(model)

	if got := collectPairs(z.all()); !slices.Equal(got, want) {
		t.Fatalf("all: got %v, want %v", got, want)
	}

	for i, p := range want {
		if rank, ok := z.rank(p.member); !ok || rank != i {
			t.Fatalf("rank of %q: got %d, %v, want %d", p.member, rank, ok, i)
		}

		if score, ok := z.score(p.member); !ok || score != p.score {
			t.Fatalf("score of %q: got %v, %v, want %v", p.member, score, ok, p.score)
		}

		if n := z.nodeAt(i); n.member != p.member {
			t.Fatalf("nodeAt(%d) = %q, want %q", i, n.member, p.member)
		}
	}

	if _, ok := z.rank("missing"); ok {
		t.Fatal("a rank for a missing member")
	}

	rev := slices.Clone(want)
	slices.Reverse(rev)

	if len(want) > 0 {
		start := rng.IntN(len(want))
		stop := start + rng.IntN(len(want)-start)

		if got := collectPairs(z.byRank(start, stop, false)); !slices.Equal(got, want[start:stop+1]) {
			t.Fatalf("byRank(%d, %d): got %v, want %v", start, stop, got, want[start:stop+1])
		}

		if got := collectPairs(z.byRank(start, stop, true)); !slices.Equal(got, rev[start:stop+1]) {
			t.Fatalf("byRank(%d, %d, rev): got %v, want %v", start, stop, got, rev[start:stop+1])
		}
	}

	r := randomRange(rng)
	outside := func(p pair) bool { return !r.contains(p.score) }

	if got, in := collectPairs(z.byScore(r, false)), slices.DeleteFunc(slices.Clone(want), outside); !slices.Equal(got, in) {
		t.Fatalf("byScore(%+v): got %v, want %v", r, got, in)
	}

	if got, in := collectPairs(z.byScore(r, true)), slices.DeleteFunc(slices.Clone(rev), outside); !slices.Equal(got, in) {
		t.Fatalf("byScore(%+v, rev): got %v, want %v", r, got, in)
	}
}

/*
@TestZsetModel runs random adds, score changes and removals against a map.
*/
func TestZsetModel(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	z := newZset()
	model := map[string]float64{}

	for i := range 20000 {
		member := "m" + strconv.Itoa(rng.IntN(500))
		_, had := model[member]

		if rng.IntN(3) == 0 {
			if got := z.remove(member); got != had {
				t.Fatalf("remove(%q) = %v, want %v", member, got, had)
			}

			delete(model, member)
		} else {
			score := randomScore(rng)

			if got := z.add(member, score); got == had {
				t.Fatalf("add(%q) = %v for a member that was there: %v", member, got, had)
			}

			model[member] = score
		}

		if i%100 == 0 {
			checkZset(t, z, model, rng)
		}
	}

	checkZset(t, z, model, rng)
}

func TestZsetEmptied(t *testing.T) {
	z := newZset()

	for i := range 1000 {
		z.add(strconv.Itoa(i), float64(i))
	}

	for i := range 1000 {
		z.remove(strconv.Itoa(i))
	}

	if z.level != 1 || z.tail != nil {
		t.Fatalf("level %d, tail %v after removing everything", z.level, z.tail)
	}

	everything := scoreRange{min: math.Inf(-1), max: math.Inf(1)}

	if got := collectPairs(z.byScore(everything, true)); len(got) != 0 {
		t.Fatalf("byScore: got %v", got)
	}

	checkZset(t, z, map[string]float64{}, rand.New(rand.NewPCG(3, 4)))

	// The levels left by the removed nodes must work again.
	for i := range 100 {
		z.add(strconv.Itoa(i), 0)
	}

	checkLinks(t, z)
}

func TestZsetClone(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	z := newZset()
	z.add("a", 1)
	z.add("b", 2)

	c := z.clone()
	c.add("a", 3)
	c.remove("b")
	c.add("c", 0)

	checkZset(t, z, map[string]float64{"a": 1, "b": 2}, rng)
	checkZset(t, c, map[string]float64{"a": 3, "c": 0}, rng)
}
