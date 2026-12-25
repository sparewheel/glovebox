package engine

import (
	"iter"
	"math/rand/v2"
)

/*
zset is a sorted set: members with float64 scores, ordered by score and then
by member. A map gives the score of a member, and a skiplist keeps the order.
The links of the skiplist count the members they pass over, so the rank of a
member and the member at a rank take O(log n) on average to find.
Scores are never NaN: the engine refuses them before they get here.
*/
type zset struct {
	generation
	scores map[string]float64
	head   *znode // holds no member; every level starts at it
	tail   *znode
	level  int // the levels in use, at least 1
	length int // the nodes in the skiplist
}

/*
znode is a member in the skiplist. next[i] is its link on level i: level 0
links every member in order, and back goes the other way on level 0.
*/
type znode struct {
	member string
	score  float64
	back   *znode
	next   []zlink
}

/*
zlink points at the next node on its level. span is the difference between the
ranks of its two ends, where the head has rank 0 and the first member rank 1.
A link to nothing spans the members after its start.
*/
type zlink struct {
	node *znode
	span int
}

const zsetMaxLevel = 32

/*
scoreRange is an interval of scores; an exclusive bound is not part of it.
*/
type scoreRange struct {
	min, max         float64
	minExcl, maxExcl bool
}

func (r scoreRange) aboveMin(s float64) bool {
	return s > r.min || (!r.minExcl && s == r.min)
}

func (r scoreRange) belowMax(s float64) bool {
	return s < r.max || (!r.maxExcl && s == r.max)
}

func (r scoreRange) contains(s float64) bool {
	return r.aboveMin(s) && r.belowMax(s)
}

func newZset() *zset {
	return &zset{
		generation: generation{bytes: zsetBase},
		scores:     make(map[string]float64),
		head:       &znode{next: make([]zlink, zsetMaxLevel)},
		level:      1,
	}
}

func (z *zset) len() int {
	return z.length
}

func (z *zset) score(member string) (float64, bool) {
	s, ok := z.scores[member]

	return s, ok
}

/*
@add sets the score of member and reports whether the member is new.
*/
func (z *zset) add(member string, score float64) bool {
	old, ok := z.scores[member]

	if ok {
		if old == score {
			return false
		}

		z.unlink(member, old)
	}

	z.scores[member] = score
	z.link(member, score)

	return !ok
}

/*
@remove removes member and reports whether it was there.
*/
func (z *zset) remove(member string) bool {
	score, ok := z.scores[member]

	if !ok {
		return false
	}

	delete(z.scores, member)
	z.unlink(member, score)

	return true
}

/*
@rank returns how many members come before member.
*/
func (z *zset) rank(member string) (int, bool) {
	score, ok := z.scores[member]

	if !ok {
		return 0, false
	}

	rank := 0
	x := z.head

	for i := z.level - 1; i >= 0; i-- {
		for next := x.next[i]; next.node != nil && next.node.before(score, member); next = x.next[i] {
			rank += next.span
			x = next.node
		}
	}

	return rank, true
}

/*
@byRank yields the members from rank start to rank stop, both included,
0 ≤ start ≤ stop < len. With rev the ranks count from the highest score and the
members come from the highest. The set must not change while it runs.
*/
func (z *zset) byRank(start, stop int, rev bool) iter.Seq2[string, float64] {
	return func(yield func(string, float64) bool) {
		n := z.nodeAt(start)

		if rev {
			n = z.nodeAt(z.length - 1 - start)
		}

		for range stop - start + 1 {
			if !yield(n.member, n.score) {
				return
			}

			if rev {
				n = n.back
			} else {
				n = n.next[0].node
			}
		}
	}
}

/*
@byScore yields the members whose scores are in r, from the lowest score, or
from the highest with rev. The set must not change while it runs.
*/
func (z *zset) byScore(r scoreRange, rev bool) iter.Seq2[string, float64] {
	return func(yield func(string, float64) bool) {
		if rev {
			for n := z.lastBelow(r); n != nil && r.aboveMin(n.score); n = n.back {
				if !yield(n.member, n.score) {
					return
				}
			}

			return
		}

		for n := z.firstAbove(r); n != nil && r.belowMax(n.score); n = n.next[0].node {
			if !yield(n.member, n.score) {
				return
			}
		}
	}
}

/*
@all yields every member from the lowest score.
The set must not change while it runs.
*/
func (z *zset) all() iter.Seq2[string, float64] {
	return func(yield func(string, float64) bool) {
		for n := z.head.next[0].node; n != nil; n = n.next[0].node {
			if !yield(n.member, n.score) {
				return
			}
		}
	}
}

/*
@clone returns a copy that shares nothing with z.
*/
func (z *zset) clone() *zset {
	c := newZset()

	for member, score := range z.all() {
		c.add(member, score)
	}

	return c
}

/*
@before reports whether n comes before a member with score.
*/
func (n *znode) before(score float64, member string) bool {
	return n.score < score || (n.score == score && n.member < member)
}

/*
@link adds a node for member, which must not be in the skiplist.
*/
func (z *zset) link(member string, score float64) {
	var (
		update [zsetMaxLevel]*znode // on each level, the last node before the new one
		rank   [zsetMaxLevel]int    // the rank of update[i]
	)

	x := z.head

	for i := z.level - 1; i >= 0; i-- {
		if i < z.level-1 {
			rank[i] = rank[i+1]
		}

		for next := x.next[i]; next.node != nil && next.node.before(score, member); next = x.next[i] {
			rank[i] += next.span
			x = next.node
		}

		update[i] = x
	}

	level := randomLevel()

	for i := z.level; i < level; i++ {
		update[i] = z.head
		rank[i] = 0
		z.head.next[i] = zlink{span: z.length}
	}

	z.level = max(z.level, level)

	n := &znode{member: member, score: score, next: make([]zlink, level)}

	for i := range level {
		prev := &update[i].next[i]
		n.next[i] = zlink{node: prev.node, span: prev.span - (rank[0] - rank[i])}
		*prev = zlink{node: n, span: rank[0] - rank[i] + 1}
	}

	// The links above the new node now pass over it.
	for i := level; i < z.level; i++ {
		update[i].next[i].span++
	}

	if update[0] != z.head {
		n.back = update[0]
	}

	if n.next[0].node != nil {
		n.next[0].node.back = n
	} else {
		z.tail = n
	}

	z.length++
}

/*
@unlink removes the node of member, which has score.
*/
func (z *zset) unlink(member string, score float64) {
	var update [zsetMaxLevel]*znode

	x := z.head

	for i := z.level - 1; i >= 0; i-- {
		for next := x.next[i].node; next != nil && next.before(score, member); next = x.next[i].node {
			x = next
		}

		update[i] = x
	}

	n := x.next[0].node

	for i := range z.level {
		prev := &update[i].next[i]

		if prev.node == n {
			*prev = zlink{node: n.next[i].node, span: prev.span + n.next[i].span - 1}
		} else {
			prev.span--
		}
	}

	if n.next[0].node != nil {
		n.next[0].node.back = n.back
	} else {
		z.tail = n.back
	}

	for z.level > 1 && z.head.next[z.level-1].node == nil {
		z.level--
	}

	z.length--
}

/*
@nodeAt returns the node with i members before it, 0 ≤ i < len.
*/
func (z *zset) nodeAt(i int) *znode {
	want := i + 1 // the head has rank 0
	rank := 0
	x := z.head

	for lvl := z.level - 1; lvl >= 0; lvl-- {
		for next := x.next[lvl]; next.node != nil && rank+next.span <= want; next = x.next[lvl] {
			rank += next.span
			x = next.node
		}

		if rank == want {
			return x
		}
	}

	return nil
}

/*
@firstAbove returns the first node whose score is above the minimum of r, or nil.
*/
func (z *zset) firstAbove(r scoreRange) *znode {
	x := z.head

	for i := z.level - 1; i >= 0; i-- {
		for next := x.next[i].node; next != nil && !r.aboveMin(next.score); next = x.next[i].node {
			x = next
		}
	}

	return x.next[0].node
}

/*
@lastBelow returns the last node whose score is below the maximum of r, or nil.
*/
func (z *zset) lastBelow(r scoreRange) *znode {
	x := z.head

	for i := z.level - 1; i >= 0; i-- {
		for next := x.next[i].node; next != nil && r.belowMax(next.score); next = x.next[i].node {
			x = next
		}
	}

	if x == z.head {
		return nil
	}

	return x
}

/*
@randomLevel picks how many levels a new node takes part in: one more level
with probability 1/4 each time.
*/
func randomLevel() int {
	level := 1

	for level < zsetMaxLevel && rand.Uint32()&3 == 0 {
		level++
	}

	return level
}
