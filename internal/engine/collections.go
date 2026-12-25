package engine

import (
	"errors"
	"fmt"
	"maps"
)

var (
	ErrWrongType = errors.New("the key holds another type of value")
	ErrNaN       = errors.New("the score is not a number")
)

/*
Kind is the type of value a key holds.
*/
type Kind uint8

const (
	KindString Kind = iota + 1
	KindHash
	KindList
	KindSet
	KindZSet
)

var kindNames = [...]string{
	KindString: "string",
	KindHash:   "hash",
	KindList:   "list",
	KindSet:    "set",
	KindZSet:   "zset",
}

func (k Kind) String() string {
	if int(k) < len(kindNames) && kindNames[k] != "" {
		return kindNames[k]
	}

	return fmt.Sprintf("Kind(%d)", uint8(k))
}

/*
collection is a value made of elements: *hash, *list, *set or *zset.
No key holds an empty collection: removing the last element deletes the key.
*/
type collection interface {
	kind() Kind
	len() int
	gen() *generation
}

/*
generation is embedded in every collection. epoch is the Store.epoch at which
this copy of the collection was made: a copy from an earlier epoch may be in a
snapshot that is still being written, so it must not change.
*/
type generation struct {
	epoch uint64
	bytes int // what the elements take, see Store.resize
}

func (g *generation) gen() *generation {
	return g
}

type hash struct {
	generation
	fields map[string][]byte
}

type set struct {
	generation
	members map[string]struct{}
}

func newHash() *hash {
	return &hash{generation: generation{bytes: hashBase}, fields: make(map[string][]byte)}
}

func newList() *list {
	return &list{generation: generation{bytes: listBase}}
}

func newSet() *set {
	return &set{generation: generation{bytes: setBase}, members: make(map[string]struct{})}
}

func (*hash) kind() Kind {
	return KindHash
}

func (*list) kind() Kind {
	return KindList
}

func (*set) kind() Kind {
	return KindSet
}

func (*zset) kind() Kind {
	return KindZSet
}

func (h *hash) len() int {
	return len(h.fields)
}

func (st *set) len() int {
	return len(st.members)
}

/*
@cloneCollection returns a copy of c that shares only the values, which are
never modified in place.
*/
func cloneCollection(c collection) collection {
	switch c := c.(type) {
	case *hash:
		return &hash{fields: maps.Clone(c.fields)}
	case *list:
		return c.clone()
	case *set:
		return &set{members: maps.Clone(c.members)}
	case *zset:
		return c.clone()
	}

	panic(fmt.Sprintf("engine: cannot clone %T", c))
}
