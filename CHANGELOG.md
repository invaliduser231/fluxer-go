# Changelog

## 0.3.1

Only the voice module, `go get github.com/invaliduser231/fluxer-go/voice@v0.3.1`.

- `Conn.Move` returns the `*fluxer.GatewayError` when Fluxer refuses the move; before, it waited until the context ended
- `Conn.Move` gives up with `voice.ErrTimeout` after `Manager.Timeout`, like `Join`
- Moving into a stage with a queue waits for its turn
- A second `Move` while one is running returns an error

## 0.3.0

The [upgrade guide](https://invaliduser231.github.io/fluxer-go/start/upgrading/) shows the breaking changes with code.

Voice:

- Calls on the new Fluxer voice server, next to LiveKit and behind the same API: QUIC media, resuming, quality limits, and end-to-end encryption (DAVE 2) in plain Go
- Cameras, screen shares and watching streams with `StartVideo`, `StartStream` and `WatchStream`; `ReceiveVideo` receives them
- `Track.ReadFrame` returns decrypted frames in order, `NewOggWriter` records them
- Bots take part in encrypted LiveKit calls once `Session.Properties.E2EECapable` is set
- Connections rejoin by themselves after a dropped network, a restarted voice server or a new gateway session, and open tracks continue
- `PrivacyCode`, `VerificationCode`, `Options.IdentityKey`, `OnSpeaking`, `OnStats`, `LiveKitOnly`
- Opus packets of other lengths than 20 ms are repacked for the Fluxer voice server, except 40 and 60 ms packets in speech mode

REST:

- Polls, soundboard sounds, stage instances, voice states, experiments and bot logout
- Single bans, role member counts, self-assignable roles, role icons, reaction pages and media downloads with `OpenMedia`
- Typed user profiles, badges and connections; OAuth2 guilds, roles, connections and authorization
- `Null` in edit types sends fields as null
- Instances report limits, badges, notices and voice origins
- Constants for about 120 error codes, new message types, permissions, guild features and audit log actions

Gateway and cache:

- Events for polls, the soundboard, stages, Go Live streams, audit log entries, forum unreads, relationships and voice signals
- Commands for Go Live streams, soundboard sounds, forum unreads and voice signals; `Subscribe` takes stage audiences and ordered member list updates
- The cache keeps soundboard sounds, stage instances, stage counts and poll votes, also in Redis
- `Session.Properties` describes the client in the identify

Fixes:

- Sessions with `Compress` work again; Fluxer rejects the window size used before
- The pacer waits before connecting, so bots with many shards are no longer closed with 4003
- Commands that an instance does not know no longer stop `Session.Run`
- `JoinedArchivedThreads` paginates by thread ID
- Titles, descriptions and spoiler flags of files in forum posts reach the server
- `%` in audit log reasons is escaped
- Searches report an index that is still being built instead of an empty result
- Cached reactions and recipients no longer change copies that were handed out

Breaking changes:

- Voice needs Go 1.27. `Options.OnTrack` takes a `*voice.Track`, `OnDisconnect` an error, `OpusTrack` returns an `*AudioTrack` with `WriteOpus`, and `Room` and `Connector` no longer use LiveKit types. `*voice.LiveKitRoom` from `Conn.Room` gives access to the LiveKit SDK
- A voice connection has one audio track at a time, a second one returns `voice.ErrBusy`
- `CurrentUser` and `OAuth.User` return `*OwnUser`
- `UserProfile` takes a `ProfileQuery`
- `ModifyRolePositions` returns only an error
- `JoinedArchivedThreads` takes a thread ID instead of a time
- `CrosspostSource.Guild` is a `CrosspostGuild`, `TokenInfo.Username` is gone
- `ThreadMembersUpdate.AddedMembers` is a `[]ThreadMemberListItem`, `PresenceUpdateBulk` is gone
- `GuildSubscription.ThreadMemberLists` is a slice instead of a pointer
- Close codes 4001, 4002 and 4005 end `Session.Run` only before `READY`, 4003 always reconnects
- `state.Store` has three more methods: `SoundboardSounds`, `StageInstances` and `StageCounts`

## 0.2.0

- Forwarding with `Client.Forward`, media-only forwards and `Message.MessageSnapshots`; messages also carry `Users` and call info
- `GUILD_MEMBER_LIST_UPDATE`, `THREAD_MEMBER_LIST_UPDATE` and `GUILD_HEALTH_UPDATE` events, thread options for `Subscribe`
- Attachments report expiry, content hash, placeholder and waveform; files can be spoilers and carry a title, duration and waveform
- Message edits can keep, change and add attachments, `EditMessageUploads`
- Channels carry forum defaults, voice connection limits, P2P, content warnings and thread counters, and forums can be set up fully on create and edit
- Channels can be placed after a sibling in `ModifyChannelPositions`
- Thread search sorts, matches all tags and returns first messages; thread members show their mute state
- The cache follows thread member updates and group DM recipients
- Member search filters by join date, account age, join source and invite; members can edit their guild profile
- Guilds report threads, visits, content warnings, the history cutoff and image sizes; guild edits cover features, MFA, NSFW and content warnings
- Message search takes every filter and exclusion of the API and returns threads
- `ExecuteWebhookNoWait`, `PurgeEmoji`, `PurgeSticker`
- Embeds carry oEmbed HTML, nested embeds and media details; follower webhooks name their source; the application includes its bot user
- Voice states report E2EE and P2P, reaction removals carry the member
- Constants for guild levels, operations and features, public user flags, reply mention preferences, attachment flags, forum settings, archive durations and `FlagGuildVisits`

## 0.1.1

- Close codes 4001, 4003 and 4005 stop `Session.Run` with a `*CloseError` instead of reconnecting forever
- No second identify while Fluxer holds the first; `ReadyTimeout` defaults to 65 seconds
- Webhook avatars in audit logs are read from `avatar_hash`
- Channel pin updates take the guild lock in the cache and no longer race with channel updates
- Concurrent `Instances.Get` calls for one origin share a single discovery
- Discovery of an https instance rejects http API endpoints, ws gateways and redirects to http

## 0.1.0

- REST client for the bot routes of the API: messages, reactions, pins, channels, group DMs, threads, forums, guilds, roles, members, bans, emojis, stickers, invites, webhooks, audit logs, search, discovery, profiles and OAuth2
- Presigned uploads for large attachments, including multipart uploads
- Webhook relays for GitHub, Slack, Instatus and Libredesk payloads
- Rate limit buckets, retries for idempotent requests and nonce-guarded sends, typed API errors
- Gateway session with resume, reconnect, invalid session handling and zstd-stream compression
- Gateway commands for presence, member requests, counts, subscriptions and voice states
- Typed events for the dispatches a bot receives and a router with typed handlers
- Shard manager with paced identifies
- Permission bitset and permission computation
- State cache for guilds, channels, threads, roles, members, users, presences, voice states, emojis, stickers and messages
- Cache flags and combinable policies, old values for updates and deletes, partial member tracking, message limits and TTL
- Member chunker, waiting for guilds after READY, read-through resolver with request collapsing, hierarchy and lookup helpers
- Pluggable cache storage with an in-memory and a Redis store
- Voice module on LiveKit: join, move, mute, leave, Ogg Opus playback, raw Opus tracks, receiving tracks
- Instance discovery for self-hosted Fluxer and a registry for bots on several instances, with a state cache per instance
- Fake server for tests with REST routes and a gateway
