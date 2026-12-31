---
title: Stages and soundboard
description: Running stage channels and working with soundboard sounds.
---

## Stages

A stage channel has speakers and an audience. Open one with a topic:

```go
_, err := client.CreateStageInstance(ctx, fluxer.NewStageInstance{
	ChannelID: stageID,
	Topic:     "Release party",
})
```

`ModifyStageInstance` changes the topic, `DeleteStageInstance` ends the stage.

The bot joins like any [voice channel](/fluxer-go/guides/voice/) and starts in the audience. With `MUTE_MEMBERS` or `MODERATE_STAGE` it can make itself a speaker:

```go
conn, err := manager.Join(ctx, guildID, stageID, voice.Options{})
suppress := false
err = client.ModifyCurrentVoiceState(ctx, guildID, fluxer.VoiceStateEdit{
	ChannelID: stageID,
	Suppress:  &suppress,
})
err = conn.PlayFile(ctx, "welcome.ogg")
```

Raised hands show up in `VoiceStateUpdate` with `RequestToSpeakTimestamp`. `SetStageSpeaker` answers them. People get an invite they have to accept, bots become speakers right away:

```go
fluxer.On(router, func(v *fluxer.VoiceStateUpdate) {
	if v.ChannelID == stageID && v.Suppress && v.RequestToSpeakTimestamp != nil {
		go client.SetStageSpeaker(ctx, v.GuildID, stageID, v.UserID, true)
	}
})
```

## Soundboard

```go
sounds, err := client.SoundboardSounds(ctx, guildID)
err = client.SendSoundboardSound(ctx, voiceChannelID, sounds[0].ID, guildID)
```

The bot has to be connected to the voice channel. `CreateSoundboardSound` takes the file as a data URI. Sounds others play arrive as `VoiceChannelEffectSend`.

Fluxer is still rolling both features out. Until a community has them, the calls answer with 403 or 404. `inst.Features.Soundboard` and `inst.Features.FluxerVoice` tell you what an instance has on.
