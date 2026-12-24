package engine

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
)

func checkList(t *testing.T, l *list, want [][]byte) {
	t.Helper()

	if l.len() != len(want) {
		t.Fatalf("len %d, want %d", l.len(), len(want))
	}

	for i, v := range want {
		if got := l.at(i); !bytes.Equal(got, v) {
			t.Fatalf("at(%d) = %q, want %q", i, got, v)
		}
	}

	if got := slices.Collect(l.values()); !slices.EqualFunc(got, want, bytes.Equal) {
		t.Fatalf("values: got %q, want %q", got, want)
	}

	if size := len(l.buf); size&(size-1) != 0 {
		t.Fatalf("buffer of %d, not a power of two", size)
	}

	// A popped slot must not keep its value alive.
	live := 0

	for _, v := range l.buf {
		if v != nil {
			live++
		}
	}

	if live != l.len() {
		t.Fatalf("%d values in the buffer, want %d", live, l.len())
	}
}

/*
@TestListModel runs random pushes and pops on both ends against a slice:
mostly pushes in the first half, so the buffer grows, and mostly pops in the
second, so it shrinks.
*/
func TestListModel(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	l := &list{}

	var want [][]byte

	for i := range 20000 {
		v := []byte(strconv.Itoa(i))
		push := rng.IntN(10) < 7

		if i >= 10000 {
			push = !push
		}

		head := rng.IntN(2) == 0

		switch {
		case push && head:
			l.pushHead(v)
			want = slices.Insert(want, 0, v)
		case push:
			l.pushTail(v)
			want = append(want, v)
		case len(want) == 0:
			continue
		case head:
			if got := l.popHead(); !bytes.Equal(got, want[0]) {
				t.Fatalf("popHead = %q, want %q", got, want[0])
			}

			want = want[1:]
		default:
			if got := l.popTail(); !bytes.Equal(got, want[len(want)-1]) {
				t.Fatalf("popTail = %q, want %q", got, want[len(want)-1])
			}

			want = want[:len(want)-1]
		}

		if i%97 == 0 {
			checkList(t, l, want)
		}
	}

	checkList(t, l, want)
}

func TestListShrinks(t *testing.T) {
	l := &list{}

	for i := range 1000 {
		l.pushTail([]byte(strconv.Itoa(i)))
	}

	for range 999 {
		l.popHead()
	}

	if len(l.buf) != minListBuffer {
		t.Fatalf("buffer of %d for one value, want %d", len(l.buf), minListBuffer)
	}

	checkList(t, l, [][]byte{[]byte("999")})
}

func TestListClone(t *testing.T) {
	l := &list{}

	// Wrap the ring around its end, so clone has to copy two parts.
	for _, v := range []string{"c", "b", "a"} {
		l.pushHead([]byte(v))
	}

	l.pushTail([]byte("d"))

	c := l.clone()
	c.popHead()
	c.pushTail([]byte("e"))

	checkList(t, l, [][]byte{[]byte("a"), []byte("b"), []byte("c"), []byte("d")})
	checkList(t, c, [][]byte{[]byte("b"), []byte("c"), []byte("d"), []byte("e")})
}
