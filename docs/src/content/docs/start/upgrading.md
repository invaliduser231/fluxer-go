---
title: Upgrading to 0.3
description: What to change in your code when you come from 0.2.
---

```sh
go get github.com/invaliduser231/fluxer-go@v0.3.0
```

If your bot uses `Session.Compress`, upgrade soon. Fluxer refuses compressed connections from older versions.

Bots that only use messages, events and the cache usually compile without changes. The rest of this page lists what doesn't.

## Voice

The voice module needs Go 1.27. Tracks no longer use LiveKit types, because a call may run on Fluxer's own voice server.

`OnTrack` receives a `*voice.Track` with decrypted frames:

```go
// 0.2
OnTrack: func(userID string, track *webrtc.TrackRemote) {
	for {
		p, _, err := track.ReadRTP()
		...
	}
}

// 0.3
OnTrack: func(t *voice.Track) {
	go func() {
		for {
			frame, err := t.ReadFrame(ctx)
			...
		}
	}()
}
```

`OnTrack` must not block anymore, so start a goroutine for the reading.

`OpusTrack` returns one value less, and packets go in without a duration:

```go
// 0.2
track, stop, err := conn.OpusTrack("music")
defer stop()
track.WriteSample(media.Sample{Data: packet, Duration: 20 * time.Millisecond}, nil)

// 0.3
track, err := conn.OpusTrack("music")
defer track.Close()
track.WriteOpus(packet)
```

A connection has one audio track at a time. A second `OpusTrack`, or `Play` while one is open, returns `voice.ErrBusy`.

`OnDisconnect` gets an `error` instead of a string. It is called later than before, because the connection first tries to come back by itself. Remove your own rejoin code.

`conn.Room()` returns the new `voice.Room`. For things only LiveKit has:

```go
if lk, ok := conn.Room().(*voice.LiveKitRoom); ok {
	lk.Room.LocalParticipant.PublishDataPacket(...)
}
```

A custom `Manager.Connect` takes a `voice.Grant`. Pass it on to `voice.Connect` when you only want to change the endpoint.

## REST

| 0.2 | 0.3 |
| --- | --- |
| `CurrentUser` and `OAuth.User` return `*User` | They return `*OwnUser`, which embeds `User`. |
| `UserProfile(ctx, userID, guildID)` | `UserProfile(ctx, userID, fluxer.ProfileQuery{GuildID: guildID})` |
| `ModifyRolePositions` returns roles and an error | It returns only an error. Read the roles with `Roles` if you need them. |
| `JoinedArchivedThreads` takes a time | It takes the ID of the last thread you have, or an empty string. |
| `CrosspostSource.Guild` is a `Guild` | It is a `CrosspostGuild` with the few fields Fluxer sends. |
| `TokenInfo.Username` | Gone, Fluxer never sent it. |

`User.Tag` leaves out the discriminator `0000`. If you compare tags, compare IDs instead.

## Gateway

- `PresenceUpdateBulk` is gone. Fluxer doesn't send that event anymore, `PresenceUpdate` covers it.
- `ThreadMembersUpdate.AddedMembers` is a `[]ThreadMemberListItem`, which adds the presence of each member.
- `GuildSubscription.ThreadMemberLists` is a plain slice instead of a pointer.
- Close codes 4001, 4002 and 4005 end `Session.Run` only before `READY`. After that the session reconnects. 4003 always reconnects.

## Your own cache store

`state.Store` has three more tables: `SoundboardSounds`, `StageInstances` and `StageCounts`. The built-in stores have them.
