package fluxer

// MemberListGroup is a group header in a member list: a hoisted role ID,
// online or offline, with the number of members in it.
type MemberListGroup struct {
	ID    string `json:"id"`
	Count int    `json:"count"`
}

// MemberListMember is a member in a member list together with its presence.
// The presence has status offline when the member is not visibly online.
type MemberListMember struct {
	Member
	Presence *Presence `json:"presence,omitempty"`
}

// MemberListItem is one position of a member list, either a Group or a Member.
// Both are nil for a member Fluxer could not load.
type MemberListItem struct {
	Group  *MemberListGroup  `json:"group,omitempty"`
	Member *MemberListMember `json:"member,omitempty"`
}

// Values of MemberListOp.Op. MemberListSync replaces a range. The others change
// one position and only come after subscribing with MemberListOrdered.
const (
	MemberListSync   = "SYNC"
	MemberListInsert = "INSERT"
	MemberListUpdate = "UPDATE"
	MemberListDelete = "DELETE"
)

// MemberListOrdered is the value of GuildSubscription.MemberListOps that asks
// for single changes instead of whole ranges.
const MemberListOrdered = 1

// MemberListOp is one change to a member list. MemberListSync puts Items at the
// inclusive index range Range, the other kinds use Index and, except for
// MemberListDelete, Item.
type MemberListOp struct {
	Op    string           `json:"op"`
	Range [2]int           `json:"range,omitzero"`
	Items []MemberListItem `json:"items,omitzero"`
	Index int              `json:"index,omitempty"`
	Item  *MemberListItem  `json:"item,omitempty"`
}

// GuildMemberListUpdate is the GUILD_MEMBER_LIST_UPDATE dispatch, sent for the
// member list ranges subscribed with Session.Subscribe. ID is the channel ID of
// the list. The fields from Ranges on are only set for an ordered list, and Base
// only when Ops change version Base of the list instead of replacing it. Use
// MemberList to apply updates of either kind.
type GuildMemberListUpdate struct {
	GuildID     string            `json:"guild_id"`
	ID          string            `json:"id"`
	ChannelID   string            `json:"channel_id,omitempty"`
	MemberCount int               `json:"member_count"`
	OnlineCount int               `json:"online_count"`
	Groups      []MemberListGroup `json:"groups"`
	Ops         []MemberListOp    `json:"ops"`
	Ranges      [][2]int          `json:"ranges,omitempty"`
	Version     int64             `json:"version,omitempty"`
	Base        *int64            `json:"base,omitempty"`
	Steps       []int             `json:"steps,omitempty"`
	Digest      uint32            `json:"digest,omitempty"`
}

// ThreadMemberListItem is a member of a thread with its presence, which is nil or
// offline when the member is not visibly online.
type ThreadMemberListItem struct {
	ThreadMember
	Presence *Presence `json:"presence,omitempty"`
}

// ThreadMemberListUpdate is the THREAD_MEMBER_LIST_UPDATE dispatch with the full
// member list, at most 1,000 members, of a thread subscribed through
// GuildSubscription.ThreadMemberLists. Resuming does not replay it.
type ThreadMemberListUpdate struct {
	GuildID  string                 `json:"guild_id"`
	ThreadID string                 `json:"thread_id"`
	Members  []ThreadMemberListItem `json:"members"`
}

// EventName returns the gateway event name GUILD_MEMBER_LIST_UPDATE.
func (GuildMemberListUpdate) EventName() string { return "GUILD_MEMBER_LIST_UPDATE" }

// EventName returns the gateway event name THREAD_MEMBER_LIST_UPDATE.
func (ThreadMemberListUpdate) EventName() string { return "THREAD_MEMBER_LIST_UPDATE" }

func init() {
	registerEvents(func() Event { return &GuildMemberListUpdate{} }, func() Event { return &ThreadMemberListUpdate{} })
}
