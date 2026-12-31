// Package voice joins Fluxer voice channels, stages and calls, and sends and receives audio and
// video.
//
// Fluxer runs a call on LiveKit or on its own voice server and decides that per channel. A
// [Manager] asks for a place in the channel, connects to the media server Fluxer names and returns
// a [Conn] that works the same on both:
//
//	manager := voice.NewManager(session, router)
//	conn, err := manager.Join(ctx, guildID, channelID, voice.Options{SelfDeaf: true})
//	if err != nil {
//		return err
//	}
//	defer conn.Leave(ctx)
//	err = conn.PlayFile(ctx, "intro.ogg")
//
// [Conn.Play] takes any Ogg Opus stream, for example the output of ffmpeg, and [Conn.OpusTrack]
// accepts Opus packets. [Options].OnTrack receives what others send, [Conn.StartVideo] turns on a
// camera and [Conn.StartStream] shares a screen.
//
// Calls on the Fluxer voice server are end-to-end encrypted, except for stages. The package needs
// no setup for that and no cgo. Fluxer lets the bot take part in encrypted LiveKit calls when
// fluxer.Session.Properties.E2EECapable is set.
package voice
