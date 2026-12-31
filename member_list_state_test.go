package fluxer_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/invaliduser231/fluxer-go"
)

func rows(l *fluxer.MemberList) []string {
	var out []string
	for at, item := range l.Rows() {
		switch {
		case item.Group != nil:
			out = append(out, fmt.Sprintf("%d:%s", at, item.Group.ID))
		case item.Member != nil:
			out = append(out, fmt.Sprintf("%d:%s", at, item.Member.User.ID))
		default:
			out = append(out, fmt.Sprintf("%d:?", at))
		}
	}
	return out
}

func applyList(t *testing.T, l *fluxer.MemberList, want bool, data string, expect ...string) {
	t.Helper()
	u := decodeEvent[*fluxer.GuildMemberListUpdate](t, "GUILD_MEMBER_LIST_UPDATE", data)
	if got := l.Apply(u); got != want {
		t.Fatalf("Apply returned %v for %s", got, data)
	}
	if got := rows(l); !slices.Equal(got, expect) {
		t.Errorf("got %v, want %v", got, expect)
	}
}

const (
	groupItem = `{"group":{"id":"online","count":2}}`
	annaItem  = `{"member":{"user":{"id":"7"}}}`
	benItem   = `{"member":{"user":{"id":"8"}}}`
	cleoItem  = `{"member":{"user":{"id":"9"}}}`
)

func TestMemberListSync(t *testing.T) {
	var l fluxer.MemberList
	applyList(t, &l, true, `{"id":"30","member_count":5,"online_count":2,"ops":[{"op":"SYNC","range":[0,99],"items":[`+groupItem+`,`+annaItem+`,`+benItem+`]}]}`,
		"0:online", "1:7", "2:8")
	applyList(t, &l, true, `{"id":"30","member_count":4,"online_count":1,"ops":[{"op":"SYNC","range":[0,99],"items":[`+groupItem+`,`+benItem+`]}]}`,
		"0:online", "1:8")
	if l.MemberCount != 4 || l.OnlineCount != 1 {
		t.Errorf("got %d members, %d online", l.MemberCount, l.OnlineCount)
	}
}

func TestMemberListOrderedOps(t *testing.T) {
	var l fluxer.MemberList
	applyList(t, &l, false, `{"base":4,"version":5,"ranges":[[0,2]],"ops":[{"op":"DELETE","index":0}]}`)
	applyList(t, &l, true, `{"version":4,"ranges":[[0,2]],"ops":[{"op":"SYNC","range":[0,2],"items":[`+groupItem+`,`+annaItem+`,`+benItem+`]}]}`,
		"0:online", "1:7", "2:8")
	applyList(t, &l, true, `{"base":4,"version":5,"ranges":[[0,2]],"steps":[1,2],"ops":[{"op":"INSERT","index":1,"item":`+cleoItem+`},
		{"op":"DELETE","index":2},{"op":"UPDATE","index":2,"item":`+benItem+`}]}`,
		"0:online", "1:9", "2:8")
	applyList(t, &l, false, `{"base":4,"version":6,"ranges":[[0,2]],"ops":[{"op":"DELETE","index":0}]}`, "0:online", "1:9", "2:8")
	applyList(t, &l, false, `{"base":5,"version":6,"ranges":[[0,2]],"steps":[2],"ops":[{"op":"DELETE","index":0}]}`, "0:online", "1:9", "2:8")
}
