---
title: Voice
description: Joining voice channels, playing and receiving audio, cameras and screen shares.
---

```sh
go get github.com/invaliduser231/fluxer-go/voice
```

Fluxer has two voice systems: LiveKit, and its own voice server that is being rolled out. Fluxer picks one per call. The `voice` module supports both behind the same API, so your code doesn't have to care.

## Joining

```go
manager := voice.NewManager(session, router)
defer manager.Close()

conn, err := manager.Join(ctx, guildID, channelID, voice.Options{SelfDeaf: true})
if err != nil {
	return err
}
defer conn.Leave(context.WithoutCancel(ctx))
```

The manager listens on the router for the voice events of your session, so it needs the same router your session feeds. An empty guild ID joins the call of a DM channel.

A refused join returns a `*fluxer.GatewayError`. The code tells you why:

```go
var refused *fluxer.GatewayError
if errors.As(err, &refused) && refused.Code == fluxer.VoiceChannelFull {
	client.Reply(ctx, m, fluxer.MessageSend{Content: "That channel is full."})
}
```

Without any answer from Fluxer, `Join` ends in `voice.ErrTimeout` after ten seconds, or after `manager.Timeout`. `conn.Move` returns the same errors, and the bot then stays in its channel.

## Playing audio

`Play` takes an Ogg Opus stream and returns when it has finished or the context ends:

```go
err := conn.PlayFile(ctx, "intro.ogg")
```

Anything ffmpeg can read becomes Ogg Opus on the fly:

```go
cmd := exec.CommandContext(ctx, "ffmpeg", "-loglevel", "error", "-i", url,
	"-c:a", "libopus", "-b:a", "96k", "-f", "ogg", "-")
out, err := cmd.StdoutPipe()
if err != nil {
	return err
}
if err := cmd.Start(); err != nil {
	return err
}
defer cmd.Wait()
err = conn.Play(ctx, out)
```

Cancel the context to skip a track. One connection plays one stream at a time; a second `Play` waits for the first.

For a mixer or a synthesizer, `OpusTrack` takes packets as you produce them. You keep the pace, one packet per 20 ms:

```go
track, err := conn.OpusTrack("music")
if err != nil {
	return err
}
defer track.Close()
for packet := range packets {
	track.WriteOpus(packet)
}
```

Call `track.Pause()` when you stop for a while, otherwise the bot keeps its speaking ring. Packets of 2.5 to 60 ms work. The Fluxer voice server only takes 20 ms, and the package repacks everything else, except 40 and 60 ms packets in Opus' speech mode, which return `voice.ErrOpusPacket`.

## Receiving

`OnTrack` gets every stream another member starts. Without it the bot receives nothing.

```go
conn, err := manager.Join(ctx, guildID, channelID, voice.Options{
	OnTrack: func(t *voice.Track) {
		go record(ctx, t)
	},
	OnSpeaking: func(s voice.Speaker) {
		log.Printf("%s speaking: %v", s.UserID, s.Speaking)
	},
})
```

```go
func record(ctx context.Context, t *voice.Track) error {
	f, err := os.Create(t.UserID + ".ogg")
	if err != nil {
		return err
	}
	defer f.Close()
	ogg, err := voice.NewOggWriter(f)
	if err != nil {
		return err
	}
	for {
		frame, err := t.ReadFrame(ctx)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := ogg.WriteOpus(frame.Data); err != nil {
			return err
		}
	}
}
```

Frames are Opus packets, already decrypted and in order. Nobody sends while they are silent, so use `frame.Timestamp` (48 kHz) to line several speakers up.

Set `ReceiveVideo` to get cameras and screen shares too. `t.Kind` tells them apart, and frames hold one encoded picture in `frame.Codec`. `t.SetQuality` picks a smaller size, `t.RequestKeyframe` asks for a picture that decodes on its own.

## Camera and screen

The bot sends pictures it already has encoded, in H.264, VP8, VP9, AV1 or H.265:

```go
camera, err := conn.StartVideo(ctx, voice.VideoOptions{
	Codec: voice.H264, Width: 1280, Height: 720, FrameRate: 30,
	OnKeyframeRequest: encoder.ForceKeyframe,
})
if err != nil {
	return err
}
defer camera.Close()
camera.WriteFrame(accessUnit)
```

`StartStream` shares a screen. Its sound goes through the stream as well:

```go
stream, err := conn.StartStream(ctx, voice.VideoOptions{Codec: voice.VP8, FrameRate: 30})
stream.WriteFrame(picture)
stream.WriteOpus(packet)
stream.Stop(ctx)
```

On LiveKit, screen shares of others arrive through `OnTrack` with `ReceiveVideo`. On the Fluxer voice server you pick the ones you want with `conn.WatchStream(ctx, userID)`; they arrive through `OnTrack` too.

## Moving, muting, leaving

```go
conn.Move(ctx, otherChannelID)
conn.SetMute(ctx, true)
conn.Leave(ctx)
```

Open tracks continue in the new channel. When a moderator disconnects the bot, the connection is closed and `OnDisconnect` runs.

If the voice server restarts or the network drops, the package reconnects by itself, usually within a few seconds, and open tracks carry on. `OnDisconnect` is only called once that has failed.

## Encryption

Calls on the Fluxer voice server are end-to-end encrypted, except for stages. `conn.PrivacyCode()` returns the code every member sees in the app, `conn.VerificationCode` the one for a single member.

The bot uses a new identity key for every connection. To keep the same verification codes, store one:

```go
key, err := dave.NewSigningKey()
os.WriteFile("voice.key", key.Bytes(), 0o600)

stored, err := os.ReadFile("voice.key")
key, err = dave.ParseSigningKey(stored)
opts := voice.Options{IdentityKey: key}
```

Some communities encrypt their LiveKit calls. Tell Fluxer that the bot can handle that. Without it the bot takes part unencrypted, and apps show the encryption of the call as broken:

```go
session.Properties.E2EECapable = true
```

LiveKit can encrypt video only in H.264 and H.265.

## Limits

- The Fluxer voice server needs outgoing UDP. On a network without it, `Options.LiveKitOnly` keeps the bot on LiveKit, and calls on the new server refuse it with `fluxer.VoiceE2EERequired`.
- Fluxer doesn't let bots into peer-to-peer channels.
- When Fluxer moves a running call to another voice server, the bot reconnects, which is audible for a moment.
