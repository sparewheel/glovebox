package engine

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

/*
now is an arbitrary fixed time in unix milliseconds: the store has no clock,
so its tests choose the time themselves.
*/
const now = 1_000_000

func TestStore(t *testing.T) {
	s := NewStore()

	if _, ok, _ := s.Get("a", now); ok {
		t.Fatal("missing key found")
	}

	s.Set("a", []byte("1"), 0)
	s.Set("a", []byte("2"), 0)

	if value, ok, _ := s.Get("a", now); !ok || string(value) != "2" {
		t.Fatalf("after overwrite: got %q, %v", value, ok)
	}

	s.Set("empty", []byte{}, 0)

	if _, ok, _ := s.Get("empty", now); !ok {
		t.Fatal("key with an empty value not found")
	}

	if !s.Exists("a", now) || s.Exists("b", now) {
		t.Fatal("Exists is wrong")
	}

	if !s.Del("a", now) || s.Del("a", now) {
		t.Fatal("Del must report true once, then false")
	}

	if s.Exists("a", now) {
		t.Fatal("key exists after Del")
	}
}

/*
A value returned by Get stays valid after the key is overwritten or deleted:
the store replaces values and never changes them in place.
*/
func TestStoreKeepsOldValues(t *testing.T) {
	s := NewStore()
	s.Set("a", []byte("old"), 0)

	old, _, _ := s.Get("a", now)

	s.Set("a", []byte("new"), 0)
	s.Del("a", now)

	if string(old) != "old" {
		t.Fatalf("old value changed to %q", old)
	}
}

func TestStoreExpiry(t *testing.T) {
	s := NewStore()
	s.Set("k", []byte("v"), now+100)

	if _, ok, _ := s.Get("k", now+99); !ok {
		t.Fatal("key expired before its deadline")
	}

	if ttl, ok := s.TTL("k", now+40); !ok || ttl != 60*time.Millisecond {
		t.Fatalf("got %s, %v; want 60ms left", ttl, ok)
	}

	if _, ok, _ := s.Get("k", now+100); ok {
		t.Fatal("key outlived its deadline")
	}

	// The read deleted the expired key, not just hid it.
	if s.Len() != 0 || len(s.expiring) != 0 {
		t.Fatalf("expired key left behind: %d entries, %d with a TTL", s.Len(), len(s.expiring))
	}
}

func TestStoreExpireAndPersist(t *testing.T) {
	s := NewStore()

	if s.Expire("missing", now+100, now) {
		t.Fatal("Expire on a missing key reported true")
	}

	s.Set("k", []byte("v"), 0)

	if ttl, _ := s.TTL("k", now); ttl != NoTTL {
		t.Fatalf("new key: got %s, want NoTTL", ttl)
	}

	if !s.Expire("k", now+100, now) {
		t.Fatal("Expire on an existing key reported false")
	}

	if ttl, _ := s.TTL("k", now); ttl != 100*time.Millisecond {
		t.Fatalf("after Expire: got %s, want 100ms", ttl)
	}

	if !s.Persist("k", now) || s.Persist("k", now) {
		t.Fatal("Persist must report true once, then false")
	}

	if ttl, _ := s.TTL("k", now); ttl != NoTTL {
		t.Fatalf("after Persist: got %s, want NoTTL", ttl)
	}

	// Set replaces the TTL.
	s.Expire("k", now+100, now)
	s.Set("k", []byte("v2"), 0)

	if ttl, _ := s.TTL("k", now); ttl != NoTTL {
		t.Fatalf("Set kept the old TTL: %s", ttl)
	}

	// A deadline that has passed deletes the key.
	if !s.Expire("k", now, now) || s.Exists("k", now) {
		t.Fatal("Expire with a past deadline did not delete the key")
	}
}

func TestSweepExpired(t *testing.T) {
	s := NewStore()

	for i := range 100 {
		s.Set(fmt.Sprint("old", i), nil, now-1)
		s.Set(fmt.Sprint("new", i), nil, now+1000)
	}

	for i := range 50 {
		s.Set(fmt.Sprint("forever", i), nil, 0)
	}

	if checked, _ := s.SweepExpired(now, 10); checked != 10 {
		t.Fatalf("checked %d keys, limit was 10", checked)
	}

	s.SweepExpired(now, 1000)

	if s.Len() != 150 || len(s.expiring) != 100 {
		t.Fatalf("got %d keys, %d with a TTL; want 150 and 100", s.Len(), len(s.expiring))
	}
}

func TestCommands(t *testing.T) {
	s := NewStore()

	setCmd{key: "a", value: []byte("1")}.apply(s, now)
	setCmd{key: "b", value: []byte("2")}.apply(s, now)

	if r := (getCmd{key: "a"}).apply(s, now); !r.found || string(r.value) != "1" {
		t.Fatalf("get: got %q, %v", r.value, r.found)
	}

	if r := (getCmd{key: "x"}).apply(s, now); r.found {
		t.Fatal("get: missing key found")
	}

	// A repeated key is counted each time it exists.
	if r := (existsCmd{keys: []string{"a", "a", "x"}}).apply(s, now); r.count != 2 {
		t.Fatalf("exists: got %d, want 2", r.count)
	}

	// A repeated key is removed once.
	if r := (delCmd{keys: []string{"a", "a", "x"}}).apply(s, now); r.count != 1 {
		t.Fatalf("del: got %d, want 1", r.count)
	}

	if r := (existsCmd{keys: []string{"a", "b"}}).apply(s, now); r.count != 1 {
		t.Fatalf("exists after del: got %d, want 1", r.count)
	}
}

func TestSetCmd(t *testing.T) {
	s := NewStore()

	if r := (setCmd{key: "k", value: []byte("1"), nx: true}).apply(s, now); r.count != 1 {
		t.Fatal("NX did not store a missing key")
	}

	if r := (setCmd{key: "k", value: []byte("2"), nx: true}).apply(s, now); r.count != 0 {
		t.Fatal("NX reported storing over an existing key")
	}

	if value, _, _ := s.Get("k", now); string(value) != "1" {
		t.Fatalf("NX overwrote the value: %q", value)
	}

	setCmd{key: "k", value: []byte("3"), ttl: 1500 * time.Microsecond}.apply(s, now)

	if ttl, _ := s.TTL("k", now); ttl != 2*time.Millisecond {
		t.Fatalf("got %s, want 2ms: the TTL must be rounded up", ttl)
	}
}

func TestIncrCmd(t *testing.T) {
	s := NewStore()

	if r := (incrCmd{key: "n", delta: 5}).apply(s, now); r.err != nil || r.number != 5 {
		t.Fatalf("missing key: got %d, %v; want 5", r.number, r.err)
	}

	if r := (incrCmd{key: "n", delta: -7}).apply(s, now); r.err != nil || r.number != -2 {
		t.Fatalf("decrement: got %d, %v; want -2", r.number, r.err)
	}

	if value, _, _ := s.Get("n", now); string(value) != "-2" {
		t.Fatalf("stored %q, want the decimal string -2", value)
	}

	s.Expire("n", now+500, now)
	incrCmd{key: "n", delta: 1}.apply(s, now)

	if ttl, _ := s.TTL("n", now); ttl != 500*time.Millisecond {
		t.Fatalf("incr changed the TTL to %s", ttl)
	}

	s.Set("text", []byte("abc"), 0)
	s.Set("empty", []byte{}, 0)
	s.Set("max", []byte("9223372036854775807"), 0)
	s.Set("min", []byte("-9223372036854775808"), 0)

	tests := []struct {
		key   string
		delta int64
		want  error
	}{
		{"text", 1, ErrNotInteger},
		{"empty", 1, ErrNotInteger},
		{"max", 1, ErrOverflow},
		{"min", -1, ErrOverflow},
	}

	for _, tt := range tests {
		if r := (incrCmd{key: tt.key, delta: tt.delta}).apply(s, now); !errors.Is(r.err, tt.want) {
			t.Errorf("%s %+d: got %v, want %v", tt.key, tt.delta, r.err, tt.want)
		}
	}

	if value, _, _ := s.Get("max", now); string(value) != "9223372036854775807" {
		t.Fatalf("a failed incr changed the value to %q", value)
	}
}
