package voicelab

import (
	"bytes"
	"encoding/binary"
	"slices"
	"strconv"

	"github.com/invaliduser231/fluxer-go/voice/dave/davetest"
)

// fakeGroup runs one transition of the encryption group after another. All members of a room act on
// each, and whoever waits meanwhile goes into the next one.
type fakeGroup struct {
	room    *fakeRoom
	server  *davetest.Server
	leaves  []*fakeSession
	epoch   uint64
	id      uint16
	waiting map[*fakeSession][]byte
	gone    []*fakeSession
	active  *fakeTransition
}

type fakeTransition struct {
	first     bool
	members   []*fakeSession
	joiners   []*fakeSession
	packages  map[*fakeSession][]byte
	proposed  bool
	committed bool
	pending   []*fakeSession
}

func newFakeGroup(r *fakeRoom) *fakeGroup {
	return &fakeGroup{room: r, waiting: map[*fakeSession][]byte{}}
}

func snowflake(n uint64) string { return strconv.FormatUint(n, 10) }

func (g *fakeGroup) must(err error) bool {
	if err != nil {
		g.room.f.t.Errorf("fake voice server: %v", err)
	}
	return err == nil
}

func (g *fakeGroup) sender() []byte {
	if g.server == nil {
		id, err := strconv.ParseUint(g.room.sessions[0].id.ChannelID, 10, 64)
		g.must(err)
		g.server, err = davetest.NewServer(id)
		g.must(err)
	}
	return g.server.ExternalSender()
}

func (g *fakeGroup) keyPackage(s *fakeSession, kp []byte) {
	g.waiting[s] = bytes.Clone(kp)
	if t := g.active; t != nil && t.first && !t.proposed {
		g.proposeFirst()
		return
	}
	g.next()
}

func (g *fakeGroup) members() []*fakeSession {
	return slices.DeleteFunc(slices.Clone(g.leaves), func(s *fakeSession) bool { return s == nil })
}

func (g *fakeGroup) next() {
	if g.active != nil {
		return
	}
	if len(g.members()) < 2 {
		if len(g.room.sessions) < 2 {
			return
		}
		g.leaves, g.gone, g.epoch, g.id = nil, nil, 0, 0
		clear(g.waiting)
		g.active = &fakeTransition{first: true, members: slices.Clone(g.room.sessions)}
		g.prepare(g.active.members, 1)
		return
	}
	t := &fakeTransition{packages: map[*fakeSession][]byte{}}
	for s, kp := range g.waiting {
		if s.live && !slices.Contains(g.leaves, s) {
			t.joiners, t.packages[s] = append(t.joiners, s), kp
		}
	}
	clear(g.waiting)
	gone := g.gone
	if len(t.joiners) == 0 && len(gone) == 0 {
		return
	}
	g.gone = nil
	g.id++
	t.members = slices.DeleteFunc(g.members(), func(s *fakeSession) bool { return slices.Contains(gone, s) })
	g.active = t
	g.prepare(append(slices.Clone(t.members), t.joiners...), g.epoch+1)
	var proposals []davetest.Proposal
	for _, s := range gone {
		i := slices.Index(g.leaves, s)
		p, err := g.server.Remove(g.epoch, uint32(i))
		g.must(err)
		proposals = append(proposals, p)
		g.leaves[i] = nil
	}
	for _, s := range t.joiners {
		p, err := g.server.Add(g.epoch, t.packages[s])
		g.must(err)
		proposals = append(proposals, p)
	}
	t.proposed = true
	for _, s := range t.members {
		s.sendBinary(27, davetest.Append(proposals...))
	}
}

func (g *fakeGroup) prepare(to []*fakeSession, epoch uint64) {
	for _, s := range to {
		s.send(24, map[string]any{"transition_id": g.id, "epoch": epoch, "protocol_version": 2})
	}
}

func (g *fakeGroup) proposeFirst() {
	t := g.active
	for _, s := range t.members {
		if g.waiting[s] == nil {
			return
		}
	}
	t.proposed, t.packages = true, map[*fakeSession][]byte{}
	adds := make([]davetest.Proposal, len(t.members))
	for i, s := range t.members {
		t.packages[s] = g.waiting[s]
		delete(g.waiting, s)
		var err error
		adds[i], err = g.server.Add(0, t.packages[s])
		g.must(err)
	}
	for i, s := range t.members {
		s.sendBinary(27, davetest.Append(slices.Delete(slices.Clone(adds), i, i+1)...))
	}
}

func (g *fakeGroup) commit(s *fakeSession, payload []byte) {
	t := g.active
	if t == nil || t.committed || !slices.Contains(t.members, s) {
		return
	}
	commit, welcome, err := davetest.Split(payload)
	if !g.must(err) {
		return
	}
	t.committed = true
	members, joiners := t.members, t.joiners
	if t.first {
		members, joiners = []*fakeSession{s}, slices.DeleteFunc(slices.Clone(t.members), func(o *fakeSession) bool { return o == s })
		g.leaves = []*fakeSession{s}
	}
	id := binary.BigEndian.AppendUint16(nil, g.id)
	for _, m := range members {
		m.sendBinary(29, id, commit)
	}
	for _, j := range joiners {
		w, err := davetest.WelcomeFor(welcome, t.packages[j])
		g.must(err)
		j.sendBinary(30, id, w)
		if i := slices.Index(g.leaves, nil); i >= 0 {
			g.leaves[i] = j
		} else {
			g.leaves = append(g.leaves, j)
		}
	}
	for len(g.leaves) > 0 && g.leaves[len(g.leaves)-1] == nil {
		g.leaves = g.leaves[:len(g.leaves)-1]
	}
	g.epoch++
	if g.id == 0 {
		g.finish()
		return
	}
	t.pending = append(slices.Clone(members), joiners...)
}

func (g *fakeGroup) finish() {
	g.active = nil
	g.next()
}

func (g *fakeGroup) ready(s *fakeSession) {
	t := g.active
	if t == nil || !t.committed {
		return
	}
	t.pending = slices.DeleteFunc(t.pending, func(o *fakeSession) bool { return o == s })
	if len(t.pending) > 0 {
		return
	}
	for _, m := range g.members() {
		m.send(22, map[string]any{"transition_id": g.id})
	}
	g.finish()
}

func (g *fakeGroup) left(s *fakeSession) {
	delete(g.waiting, s)
	if slices.Contains(g.leaves, s) {
		g.gone = append(g.gone, s)
	}
	if t := g.active; t != nil && t.committed {
		g.ready(s)
		return
	}
	g.next()
}
