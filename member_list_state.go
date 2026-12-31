package fluxer

import (
	"iter"
	"maps"
	"slices"
)

// MemberList keeps the subscribed part of one channel's member list up to date from
// GuildMemberListUpdate events. The zero value is an empty list. It is not safe for concurrent use.
type MemberList struct {
	MemberCount int
	OnlineCount int
	Groups      []MemberListGroup

	rows    map[int]MemberListItem
	version int64
}

// Apply updates the list. It returns false and leaves the list unchanged when an ordered update does
// not follow on the last one. Subscribe to the channel again in that case to get the full ranges.
func (l *MemberList) Apply(u *GuildMemberListUpdate) bool {
	rows := map[int]MemberListItem{}
	switch {
	case u.Base != nil:
		if *u.Base != l.version || l.rows == nil {
			return false
		}
		rows = maps.Clone(l.rows)
	case u.Version == 0:
		maps.Copy(rows, l.rows)
	}
	steps := u.Steps
	if len(steps) == 0 {
		steps = []int{len(u.Ops)}
	}
	ops := u.Ops
	for _, n := range steps {
		if n < 0 || n > len(ops) {
			return false
		}
		for _, op := range ops[:n] {
			if rows = applyListOp(rows, op); rows == nil {
				return false
			}
		}
		if u.Version != 0 {
			maps.DeleteFunc(rows, func(at int, _ MemberListItem) bool { return !inRanges(at, u.Ranges) })
		}
		ops = ops[n:]
	}
	if len(ops) > 0 {
		return false
	}
	l.rows, l.version = rows, u.Version
	l.MemberCount, l.OnlineCount, l.Groups = u.MemberCount, u.OnlineCount, u.Groups
	return true
}

// Rows yields the known positions of the list with their index, in order.
func (l *MemberList) Rows() iter.Seq2[int, MemberListItem] {
	return func(yield func(int, MemberListItem) bool) {
		for _, at := range slices.Sorted(maps.Keys(l.rows)) {
			if !yield(at, l.rows[at]) {
				return
			}
		}
	}
}

func inRanges(at int, ranges [][2]int) bool {
	return slices.ContainsFunc(ranges, func(r [2]int) bool { return r[0] <= at && at <= r[1] })
}

func applyListOp(rows map[int]MemberListItem, op MemberListOp) map[int]MemberListItem {
	var item MemberListItem
	if op.Item != nil {
		item = *op.Item
	}
	switch op.Op {
	case MemberListSync:
		maps.DeleteFunc(rows, func(at int, _ MemberListItem) bool { return op.Range[0] <= at && at <= op.Range[1] })
		for i, it := range op.Items {
			rows[op.Range[0]+i] = it
		}
	case MemberListUpdate:
		rows[op.Index] = item
	case MemberListInsert:
		rows = shiftRows(rows, op.Index, 1)
		rows[op.Index] = item
	case MemberListDelete:
		delete(rows, op.Index)
		rows = shiftRows(rows, op.Index, -1)
	default:
		return nil
	}
	return rows
}

func shiftRows(rows map[int]MemberListItem, from, by int) map[int]MemberListItem {
	out := make(map[int]MemberListItem, len(rows)+1)
	for at, item := range rows {
		if at >= from {
			at += by
		}
		out[at] = item
	}
	return out
}
