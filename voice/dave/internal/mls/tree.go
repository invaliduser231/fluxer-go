package mls

import (
	"bytes"
	"fmt"
	"slices"
)

const (
	nodeLeaf   = 1
	nodeParent = 2
	// maxLeaves is far above the 1,024 connections of a room.
	maxLeaves = 1 << 16
)

type parentNode struct {
	encryption []byte
	parentHash []byte
	unmerged   []uint32
}

type node struct {
	leaf   *Leaf
	parent *parentNode
	hash   []byte
}

func (n *node) blank() bool { return n.leaf == nil && n.parent == nil }

func (n *node) encryption() []byte {
	if n.leaf != nil {
		return n.leaf.encryption
	}
	return n.parent.encryption
}

// tree is a ratchet tree. Leaves and parents are immutable, so a clone is shallow.
type tree struct{ nodes []node }

func (t *tree) clone() *tree { return &tree{slices.Clone(t.nodes)} }

func (t *tree) leaves() uint32 { return uint32(len(t.nodes)+1) / 2 }

func (t *tree) root() uint32 { return uint32(len(t.nodes)) / 2 }

func (t *tree) leaf(i uint32) *Leaf {
	if i >= t.leaves() {
		return nil
	}
	return t.nodes[2*i].leaf
}

func (t *tree) each(f func(i uint32, l *Leaf) error) error {
	for i := range t.leaves() {
		if l := t.leaf(i); l != nil {
			if err := f(i, l); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *tree) path(x uint32) []uint32 {
	var out []uint32
	for x != t.root() {
		x = parent(x)
		out = append(out, x)
	}
	return out
}

func (t *tree) dirty(i uint32) {
	t.nodes[2*i].hash = nil
	for _, x := range t.path(2 * i) {
		t.nodes[x].hash = nil
	}
}

func (t *tree) add(l *Leaf) uint32 {
	i := uint32(0)
	for i < t.leaves() && t.leaf(i) != nil {
		i++
	}
	if i == t.leaves() {
		t.nodes = append(t.nodes, make([]node, len(t.nodes)+1)...)
	}
	t.nodes[2*i].leaf = l
	for _, x := range t.path(2 * i) {
		if p := t.nodes[x].parent; p != nil {
			at, _ := slices.BinarySearch(p.unmerged, i)
			t.nodes[x].parent = &parentNode{p.encryption, p.parentHash, slices.Insert(slices.Clone(p.unmerged), at, i)}
		}
	}
	t.dirty(i)
	return i
}

func (t *tree) blank(i uint32) {
	t.nodes[2*i] = node{}
	for _, x := range t.path(2 * i) {
		t.nodes[x] = node{}
	}
}

func (t *tree) truncate() {
	for t.leaves() > 1 {
		half := t.leaves() / 2
		for i := half; i < 2*half; i++ {
			if t.leaf(i) != nil {
				return
			}
		}
		t.nodes = t.nodes[:len(t.nodes)/2]
	}
}

func (t *tree) resolution(x uint32) []uint32 {
	n := &t.nodes[x]
	switch {
	case n.leaf != nil:
		return []uint32{x}
	case n.parent != nil:
		out := []uint32{x}
		for _, i := range n.parent.unmerged {
			out = append(out, 2*i)
		}
		return out
	case level(x) == 0:
		return nil
	}
	return append(t.resolution(left(x)), t.resolution(right(x))...)
}

type pathStep struct {
	node       uint32
	copath     uint32
	resolution []uint32
}

// filtered returns the filtered direct path of a leaf.
func (t *tree) filtered(i uint32) []pathStep {
	var out []pathStep
	for x := 2 * i; x != t.root(); x = parent(x) {
		if res := t.resolution(sibling(x)); len(res) > 0 {
			out = append(out, pathStep{parent(x), sibling(x), res})
		}
	}
	return out
}

func (t *tree) hash(x uint32) []byte {
	if n := &t.nodes[x]; n.hash == nil {
		n.hash = t.hashWithout(x, nil)
	}
	return t.nodes[x].hash
}

// hashWithout returns the tree hash of a subtree as it was before the given leaves were
// added.
func (t *tree) hashWithout(x uint32, except []uint32) []byte {
	excluded := slices.ContainsFunc(except, func(i uint32) bool { return below(2*i, x) })
	n := &t.nodes[x]
	if !excluded && n.hash != nil {
		return n.hash
	}
	var w writer
	if level(x) == 0 {
		w.u8(nodeLeaf)
		w.u32(x / 2)
		w.flag(n.leaf != nil && !excluded)
		if n.leaf != nil && !excluded {
			w.raw(n.leaf.raw)
		}
		return hash(w.b)
	}
	w.u8(nodeParent)
	w.flag(n.parent != nil)
	if n.parent != nil {
		w.parentNode(n.parent, except)
	}
	if excluded {
		w.vec(t.hashWithout(left(x), except))
		w.vec(t.hashWithout(right(x), except))
	} else {
		w.vec(t.hash(left(x)))
		w.vec(t.hash(right(x)))
	}
	return hash(w.b)
}

func (w *writer) parentNode(p *parentNode, except []uint32) {
	w.vec(p.encryption)
	w.vec(p.parentHash)
	w.nested(func(w *writer) {
		for _, i := range p.unmerged {
			if !slices.Contains(except, i) {
				w.u32(i)
			}
		}
	})
}

func (r *reader) parentNode() *parentNode {
	p := &parentNode{encryption: r.vec(), parentHash: r.vec()}
	r.each(func(r *reader) { p.unmerged = append(p.unmerged, r.u32()) })
	return p
}

func parentHash(p *parentNode, siblingHash []byte) []byte {
	var w writer
	w.vec(p.encryption)
	w.vec(p.parentHash)
	w.vec(siblingHash)
	return hash(w.b)
}

// chain returns the parents of an update path and the parent hash of its leaf.
func (t *tree) chain(path []pathStep, keys [][]byte) ([]*parentNode, []byte) {
	parents := make([]*parentNode, len(path))
	var h []byte
	for i := len(path) - 1; i >= 0; i-- {
		parents[i] = &parentNode{encryption: keys[i], parentHash: h}
		h = parentHash(parents[i], t.hash(path[i].copath))
	}
	return parents, h
}

func (t *tree) setPath(i uint32, l *Leaf, path []pathStep, parents []*parentNode) {
	t.blank(i)
	t.nodes[2*i].leaf = l
	for j, step := range path {
		t.nodes[step.node].parent = parents[j]
	}
}

func (w *writer) tree(t *tree) {
	last := len(t.nodes)
	for last > 0 && t.nodes[last-1].blank() {
		last--
	}
	w.nested(func(w *writer) {
		for _, n := range t.nodes[:last] {
			w.flag(!n.blank())
			switch {
			case n.leaf != nil:
				w.u8(nodeLeaf)
				w.raw(n.leaf.raw)
			case n.parent != nil:
				w.u8(nodeParent)
				w.parentNode(n.parent, nil)
			}
		}
	})
}

func (r *reader) tree() *tree {
	t := &tree{}
	r.each(func(r *reader) {
		var n node
		if r.flag() {
			switch kind := r.u8(); {
			case kind == nodeLeaf && len(t.nodes)%2 == 0:
				n.leaf = r.leaf()
			case kind == nodeParent && len(t.nodes)%2 == 1:
				n.parent = r.parentNode()
			default:
				r.bad = true
			}
		}
		if len(t.nodes) >= 2*maxLeaves-1 {
			r.bad = true
			return
		}
		t.nodes = append(t.nodes, n)
	})
	if n := len(t.nodes); r.bad || n%2 == 0 || t.nodes[n-1].blank() {
		r.bad = true
		return t
	}
	size := 1
	for size < len(t.nodes) {
		size = 2*size + 1
	}
	t.nodes = append(t.nodes, make([]node, size-len(t.nodes))...)
	return t
}

// validate checks a tree received in a welcome.
func (t *tree) validate(group []byte) error {
	if err := t.unique(); err != nil {
		return err
	}
	if err := t.each(func(i uint32, l *Leaf) error { return l.verify(group, i) }); err != nil {
		return err
	}
	for x := range t.nodes {
		p := t.nodes[x].parent
		if p != nil && !t.validUnmerged(uint32(x), p) {
			return fmt.Errorf("%w: unmerged leaves", ErrInvalid)
		}
	}
	for x := range t.nodes {
		p, x := t.nodes[x].parent, uint32(x)
		switch {
		case p == nil:
		case !validPublicKey(p.encryption):
			return fmt.Errorf("%w: parent encryption key", ErrInvalid)
		case !t.parentHashed(x, left(x), right(x)) && !t.parentHashed(x, right(x), left(x)):
			return fmt.Errorf("%w: parent hash", ErrInvalid)
		}
	}
	return nil
}

func (t *tree) validUnmerged(x uint32, p *parentNode) bool {
	for j, i := range p.unmerged {
		if j > 0 && i <= p.unmerged[j-1] || i >= t.leaves() || !below(2*i, x) || t.leaf(i) == nil {
			return false
		}
		for y := parent(2 * i); y != x; y = parent(y) {
			if q := t.nodes[y].parent; q != nil && !slices.Contains(q.unmerged, i) {
				return false
			}
		}
	}
	return true
}

func (t *tree) parentHashed(x, child, other uint32) bool {
	p := t.nodes[x].parent
	want := parentHash(p, t.hashWithout(other, p.unmerged))
	res := t.resolution(child)
	for j, y := range res {
		n := &t.nodes[y]
		if n.leaf != nil && (n.leaf.source != sourceCommit || !bytes.Equal(n.leaf.parentHash, want)) ||
			n.parent != nil && !bytes.Equal(n.parent.parentHash, want) {
			continue
		}
		var unmerged []uint32
		for _, i := range p.unmerged {
			if below(2*i, child) {
				unmerged = append(unmerged, 2*i)
			}
		}
		rest := slices.Delete(slices.Clone(res), j, j+1)
		slices.Sort(rest)
		return slices.Equal(rest, unmerged)
	}
	return false
}

// unique checks that users, signature keys and encryption keys occur once.
func (t *tree) unique() error {
	users, signatures, keys := map[uint64]bool{}, map[string]bool{}, map[string]bool{}
	for x := range t.nodes {
		n := &t.nodes[x]
		if n.blank() {
			continue
		}
		if keys[string(n.encryption())] {
			return fmt.Errorf("%w: duplicate encryption key", ErrInvalid)
		}
		keys[string(n.encryption())] = true
		if n.leaf == nil {
			continue
		}
		if users[n.leaf.UserID()] || signatures[string(n.leaf.signatureKey)] {
			return fmt.Errorf("%w: duplicate member", ErrInvalid)
		}
		users[n.leaf.UserID()], signatures[string(n.leaf.signatureKey)] = true, true
	}
	return nil
}
