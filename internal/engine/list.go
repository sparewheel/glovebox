package engine

import "iter"

/*
list is a sequence of values with cheap access at both ends: a ring buffer
whose size is a power of two. Pushing and popping at either end and reading by
index take O(1). The buffer doubles when it is full and halves when less than
a quarter of it is used, so a list that shrinks gives its memory back.
*/
type list struct {
	generation
	buf  [][]byte
	head int // the index in buf of the first value
	n    int
}

const minListBuffer = 8

func (l *list) len() int {
	return l.n
}

/*
@at returns the value at index i, 0 ≤ i < len.
*/
func (l *list) at(i int) []byte {
	return l.buf[l.slot(i)]
}

func (l *list) pushHead(v []byte) {
	l.grow()
	l.head = (l.head - 1) & (len(l.buf) - 1)
	l.buf[l.head] = v
	l.n++
}

func (l *list) pushTail(v []byte) {
	l.grow()
	l.buf[l.slot(l.n)] = v
	l.n++
}

/*
@popHead removes and returns the first value. The list must not be empty.
*/
func (l *list) popHead() []byte {
	v := l.buf[l.head]
	l.buf[l.head] = nil
	l.head = (l.head + 1) & (len(l.buf) - 1)
	l.n--
	l.shrink()

	return v
}

/*
@popTail removes and returns the last value. The list must not be empty.
*/
func (l *list) popTail() []byte {
	i := l.slot(l.n - 1)
	v := l.buf[i]
	l.buf[i] = nil
	l.n--
	l.shrink()

	return v
}

/*
@values yields the values from the first to the last.
The list must not change while it runs.
*/
func (l *list) values() iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		for i := range l.n {
			if !yield(l.at(i)) {
				return
			}
		}
	}
}

/*
@clone returns a copy that shares only the values, which are never modified.
*/
func (l *list) clone() *list {
	c := &list{buf: make([][]byte, len(l.buf)), n: l.n}
	l.copyTo(c.buf)

	return c
}

func (l *list) slot(i int) int {
	return (l.head + i) & (len(l.buf) - 1)
}

func (l *list) grow() {
	if l.n == len(l.buf) {
		l.resize(max(minListBuffer, 2*len(l.buf)))
	}
}

func (l *list) shrink() {
	if len(l.buf) > minListBuffer && l.n < len(l.buf)/4 {
		l.resize(len(l.buf) / 2)
	}
}

func (l *list) resize(size int) {
	buf := make([][]byte, size)
	l.copyTo(buf)
	l.buf = buf
	l.head = 0
}

/*
@copyTo copies the values in order to the start of dst.
*/
func (l *list) copyTo(dst [][]byte) {
	k := copy(dst, l.buf[l.head:min(l.head+l.n, len(l.buf))])
	copy(dst[k:], l.buf[:l.n-k])
}
