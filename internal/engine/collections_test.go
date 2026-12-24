package engine

import (
	"bytes"
	"errors"
	"fmt"
	"iter"
	"maps"
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sparewheel/glovebox/internal/storage"
)

func TestStoreCollections(t *testing.T) {
	s := NewStore()

	if added, err := s.HSet("h", "f", []byte("1"), now); err != nil || !added {
		t.Fatalf("HSet of a new field: %v, %v", added, err)
	}

	if added, _ := s.HSet("h", "f", []byte("2"), now); added {
		t.Fatal("HSet reported an existing field as new")
	}

	if h, _, _ := find[*hash](s, "h", now); string(h.fields["f"]) != "2" {
		t.Fatalf("field holds %q, want 2", h.fields["f"])
	}

	s.Push("l", []byte("b"), true, now)
	s.Push("l", []byte("a"), true, now)

	if n, _ := s.Push("l", []byte("c"), false, now); n != 3 {
		t.Fatalf("Push returned length %d, want 3", n)
	}

	if got, _ := s.Pop("l", false, 2, now); string(bytes.Join(got, []byte(","))) != "c,b" {
		t.Fatalf("Pop from the tail gave %q, want c then b", got)
	}

	if added, _ := s.SAdd("s", "m", now); !added {
		t.Fatal("SAdd of a new member reported false")
	}

	if added, _ := s.SAdd("s", "m", now); added {
		t.Fatal("SAdd reported an existing member as new")
	}

	if added, _ := s.ZAdd("z", "m", 1, now); !added {
		t.Fatal("ZAdd of a new member reported false")
	}

	if added, _ := s.ZAdd("z", "m", 2, now); added {
		t.Fatal("ZAdd reported a new score as a new member")
	}

	if _, err := s.ZAdd("z", "n", math.NaN(), now); !errors.Is(err, ErrNaN) {
		t.Fatalf("ZAdd of NaN: got %v, want ErrNaN", err)
	}

	for key, want := range map[string]Kind{"h": KindHash, "l": KindList, "s": KindSet, "z": KindZSet} {
		if kind, ok := s.Type(key, now); !ok || kind != want {
			t.Fatalf("%s: got %v, %v, want %v", key, kind, ok, want)
		}
	}

	// Removing the last element deletes the key.
	s.HDel("h", "f", now)
	s.Pop("l", true, 5, now)
	s.SRem("s", "m", now)
	s.ZRem("z", "m", now)

	if n := s.Len(); n != 0 {
		t.Fatalf("%d keys left after removing every element", n)
	}

	// Removing what is not there changes nothing and is not an error.
	for name, err := range map[string]error{
		"HDel": second(s.HDel("h", "f", now)),
		"Pop":  second(s.Pop("l", true, 1, now)),
		"SRem": second(s.SRem("s", "m", now)),
		"ZRem": second(s.ZRem("z", "m", now)),
	} {
		if err != nil {
			t.Errorf("%s on a missing key: %v", name, err)
		}
	}
}

func TestStoreWrongType(t *testing.T) {
	s := NewStore()
	s.Set("str", []byte("x"), 0)
	s.HSet("h", "f", []byte("1"), now)

	for name, err := range map[string]error{
		"HSet on a string": second(s.HSet("str", "f", nil, now)),
		"HDel on a string": second(s.HDel("str", "f", now)),
		"Push on a hash":   second(s.Push("h", nil, true, now)),
		"Pop on a hash":    second(s.Pop("h", true, 1, now)),
		"SAdd on a hash":   second(s.SAdd("h", "m", now)),
		"SRem on a hash":   second(s.SRem("h", "m", now)),
		"ZAdd on a hash":   second(s.ZAdd("h", "m", 1, now)),
		"ZRem on a hash":   second(s.ZRem("h", "m", now)),
	} {
		if !errors.Is(err, ErrWrongType) {
			t.Errorf("%s: got %v, want ErrWrongType", name, err)
		}
	}

	if _, _, err := s.Get("h", now); !errors.Is(err, ErrWrongType) {
		t.Errorf("Get on a hash: got %v, want ErrWrongType", err)
	}

	if kind, _ := s.Type("str", now); kind != KindString {
		t.Fatalf("str became a %v", kind)
	}

	// Set replaces a value of any type.
	s.Set("h", []byte("y"), 0)

	if value, _, err := s.Get("h", now); err != nil || string(value) != "y" {
		t.Fatalf("after Set: got %q, %v", value, err)
	}
}

/*
@TestStoreJournalsExpiry checks that deleting an expired key is recorded,
whoever deletes it.
*/
func TestStoreJournalsExpiry(t *testing.T) {
	for name, deleteExpired := range map[string]func(s *Store){
		"a read":    func(s *Store) { s.Exists("k", now+10) },
		"the sweep": func(s *Store) { s.SweepExpired(now+10, math.MaxInt) },
		"Scan":      func(s *Store) { s.Scan(0, math.MaxInt, ScanFilter{}, now+10) },
	} {
		s := NewStore()
		s.logging = true
		s.Set("k", nil, now+10)
		deleteExpired(s)

		want := []storage.Record{
			{Op: storage.OpSet, Key: "k", ExpireAt: now + 10},
			{Op: storage.OpDel, Key: "k"},
		}

		if !reflect.DeepEqual(s.changes, want) {
			t.Errorf("%s: recorded %v, want %v", name, s.changes, want)
		}
	}
}

func TestStoreCopyOnWrite(t *testing.T) {
	s := NewStore()
	keys := []string{"h", "l", "s", "z"}

	coll := func(key string) collection {
		return s.shards[s.shardIndex(key)][key].coll
	}

	change := func(v string) {
		s.HSet("h", v, []byte(v), now)
		s.Push("l", []byte(v), false, now)
		s.SAdd("s", v, now)
		s.ZAdd("z", v, 1, now)
	}

	change("a")

	before := map[string]collection{}

	for _, key := range keys {
		before[key] = coll(key)
	}

	snapshot := s.Snapshot(now)
	change("b")

	copies := map[string]collection{}

	for _, key := range keys {
		if copies[key] = coll(key); copies[key] == before[key] {
			t.Errorf("%s was changed in place while a snapshot holds it", key)
		}
	}

	change("c")

	for _, key := range keys {
		if coll(key) != copies[key] {
			t.Errorf("%s was copied again in the same epoch", key)
		}
	}

	n := 0

	for rec := range snapshot {
		if rec.Field != "a" && string(rec.Value) != "a" {
			t.Errorf("the snapshot holds a later change: %v", rec)
		}

		n++
	}

	if n != len(keys) {
		t.Fatalf("the snapshot holds %d records, want %d", n, len(keys))
	}
}

/*
@dump renders the live keys of s at now: each with its kind, its deadline and
its contents in a fixed order.
*/
func dump(t *testing.T, s *Store, now int64) map[string]string {
	t.Helper()

	out := map[string]string{}

	for i := range s.shards {
		for key, e := range s.shards[i] {
			if e.expired(now) {
				continue
			}

			var parts []string

			switch c := e.coll.(type) {
			case nil:
				parts = []string{string(e.value)}
			case *hash:
				for field, value := range c.fields {
					parts = append(parts, field+"="+string(value))
				}

				slices.Sort(parts)
			case *list:
				for value := range c.values() {
					parts = append(parts, string(value))
				}
			case *set:
				parts = slices.Sorted(maps.Keys(c.members))
			case *zset:
				for member, score := range c.all() {
					parts = append(parts, fmt.Sprintf("%s=%g", member, score))
				}
			}

			if e.coll != nil && len(parts) == 0 {
				t.Fatalf("%s holds an empty %v", key, e.kind())
			}

			out[key] = fmt.Sprintf("%v %d %s", e.kind(), e.expireAt, strings.Join(parts, " "))
		}
	}

	return out
}

/*
@randomChange runs one random command on a few keys, so that keys often
change their type, expire and come back. Errors such as ErrWrongType are part
of the game: such a command must change nothing and record nothing.
*/
func randomChange(s *Store, rng *rand.Rand, now int64) {
	key := "k" + strconv.Itoa(rng.IntN(12))
	field := "f" + strconv.Itoa(rng.IntN(6))
	value := []byte(strconv.Itoa(rng.IntN(100)))

	switch rng.IntN(14) {
	case 0:
		s.Set(key, value, 0)
	case 1:
		s.Set(key, value, now+int64(rng.IntN(50)))
	case 2:
		s.Del(key, now)
	case 3:
		s.Expire(key, now+int64(rng.IntN(60)-10), now)
	case 4:
		s.Persist(key, now)
	case 5:
		s.HSet(key, field, value, now)
	case 6:
		s.HDel(key, field, now)
	case 7:
		s.Push(key, value, rng.IntN(2) == 0, now)
	case 8:
		s.Pop(key, rng.IntN(2) == 0, 1+rng.IntN(3), now)
	case 9:
		s.SAdd(key, field, now)
	case 10:
		s.SRem(key, field, now)
	case 11:
		s.ZAdd(key, field, float64(rng.IntN(5)), now)
	case 12:
		s.ZRem(key, field, now)
	case 13:
		s.Exists(key, now)
	}
}

/*
@TestStoreReplay makes random changes of every kind, with keys expiring on the
way, and rebuilds the store twice: from the whole journal, and from a snapshot
taken halfway plus the rest of the journal. The snapshot is read only at the
end, so the test also checks that later changes do not leak into it.
*/
func TestStoreReplay(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 8))
	live := NewStore()
	live.logging = true
	clock := int64(now)

	var (
		journal  []storage.Record
		snapshot iter.Seq[storage.Record]
		snapAt   int
	)

	for i := range 20000 {
		clock += int64(rng.IntN(3))
		randomChange(live, rng, clock)

		live.flushChanges(func(rec storage.Record) error {
			journal = append(journal, rec)

			return nil
		})

		if i == 10000 {
			snapshot, snapAt = live.Snapshot(clock), len(journal)
		}
	}

	later := clock + 20
	want := dump(t, live, later)

	replay := func(name string, recs iter.Seq[storage.Record]) {
		t.Helper()

		s := NewStore()

		for rec := range recs {
			if err := s.Apply(rec); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}

		s.SweepExpired(later, math.MaxInt)

		if got := dump(t, s, later); !maps.Equal(got, want) {
			t.Fatalf("%s:\n got %v\nwant %v", name, got, want)
		}

		if s.Len() != len(want) {
			t.Fatalf("%s: %d keys after the sweep, want %d", name, s.Len(), len(want))
		}
	}

	replay("journal", slices.Values(journal))

	replay("snapshot", func(yield func(storage.Record) bool) {
		for rec := range snapshot {
			if !yield(rec) {
				return
			}
		}

		for _, rec := range journal[snapAt:] {
			if !yield(rec) {
				return
			}
		}
	})
}

/*
@TestStoreScan scans with keys coming and going on the way: every key that
exists for the whole scan must come back exactly once.
*/
func TestStoreScan(t *testing.T) {
	s := NewStore()

	for i := range 5000 {
		s.Set("stable"+strconv.Itoa(i), nil, 0)
		s.Set("going"+strconv.Itoa(i), nil, 0)
	}

	s.HSet("hash", "f", nil, now)

	seen := map[string]int{}
	cursor, calls := uint64(0), 0

	for {
		var keys []string

		keys, cursor = s.Scan(cursor, 100, ScanFilter{}, now)
		calls++

		for _, key := range keys {
			seen[key]++
		}

		s.Del("going"+strconv.Itoa(calls), now)
		s.Set("new"+strconv.Itoa(calls), nil, 0)

		if cursor == 0 {
			break
		}
	}

	for i := range 5000 {
		if key := "stable" + strconv.Itoa(i); seen[key] != 1 {
			t.Fatalf("%s seen %d times", key, seen[key])
		}
	}

	if calls < 50 {
		t.Fatalf("the scan took %d calls with count 100 for 10001 keys", calls)
	}

	hashes, _ := s.Scan(0, math.MaxInt, ScanFilter{Kind: KindHash}, now)
	matched, _ := s.Scan(0, math.MaxInt, ScanFilter{Match: "stable1?"}, now)
	slices.Sort(matched)

	if !slices.Equal(hashes, []string{"hash"}) {
		t.Fatalf("Kind filter: got %v", hashes)
	}

	if want := []string{"stable10", "stable11", "stable12", "stable13", "stable14", "stable15", "stable16", "stable17", "stable18", "stable19"}; !slices.Equal(matched, want) {
		t.Fatalf("Match filter: got %v, want %v", matched, want)
	}

	if keys, next := s.Scan(shardCount, 10, ScanFilter{}, now); len(keys) != 0 || next != 0 {
		t.Fatalf("a cursor past the end gave %v, %d", keys, next)
	}
}
