package engine

import "testing"

func TestStore(t *testing.T) {
	s := NewStore()

	if _, ok := s.Get("a"); ok {
		t.Fatal("missing key found")
	}

	s.Set("a", []byte("1"))
	s.Set("a", []byte("2"))

	if value, ok := s.Get("a"); !ok || string(value) != "2" {
		t.Fatalf("after overwrite: got %q, %v", value, ok)
	}

	s.Set("empty", []byte{})

	if _, ok := s.Get("empty"); !ok {
		t.Fatal("key with an empty value not found")
	}

	if !s.Exists("a") || s.Exists("b") {
		t.Fatal("Exists is wrong")
	}

	if !s.Del("a") || s.Del("a") {
		t.Fatal("Del must report true once, then false")
	}

	if s.Exists("a") {
		t.Fatal("key exists after Del")
	}
}

/*
A value returned by Get stays valid after the key is overwritten or deleted:
the store replaces values and never changes them in place.
*/
func TestStoreKeepsOldValues(t *testing.T) {
	s := NewStore()
	s.Set("a", []byte("old"))

	old, _ := s.Get("a")

	s.Set("a", []byte("new"))
	s.Del("a")

	if string(old) != "old" {
		t.Fatalf("old value changed to %q", old)
	}
}

func TestCommands(t *testing.T) {
	s := NewStore()

	setCmd{key: "a", value: []byte("1")}.apply(s)
	setCmd{key: "b", value: []byte("2")}.apply(s)

	if r := (getCmd{key: "a"}).apply(s); !r.found || string(r.value) != "1" {
		t.Fatalf("get: got %q, %v", r.value, r.found)
	}

	if r := (getCmd{key: "x"}).apply(s); r.found {
		t.Fatal("get: missing key found")
	}

	// A repeated key is counted each time it exists.
	if r := (existsCmd{keys: []string{"a", "a", "x"}}).apply(s); r.count != 2 {
		t.Fatalf("exists: got %d, want 2", r.count)
	}

	// A repeated key is removed once.
	if r := (delCmd{keys: []string{"a", "a", "x"}}).apply(s); r.count != 1 {
		t.Fatalf("del: got %d, want 1", r.count)
	}

	if r := (existsCmd{keys: []string{"a", "b"}}).apply(s); r.count != 1 {
		t.Fatalf("exists after del: got %d, want 1", r.count)
	}
}
