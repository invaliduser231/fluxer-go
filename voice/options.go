package voice

import (
	"log/slog"

	"github.com/invaliduser231/fluxer-go/voice/dave"
)

// Speaker tells that another connection started or stopped speaking.
type Speaker struct {
	UserID       string
	ConnectionID string
	Speaking     bool
	// Priority is set for priority speakers on the Fluxer voice server.
	Priority bool
}

// Options configures a connection made by Manager.Join. The callbacks run on the goroutines of the
// connection and must not block.
type Options struct {
	// SelfMute joins with the bot muted.
	SelfMute bool
	// SelfDeaf joins with the bot deafened.
	SelfDeaf bool
	// Priority sends as a priority speaker where the bot has the permission. Only the Fluxer voice
	// server knows priority speakers.
	Priority bool
	// OnTrack is called for every stream another connection starts. Without it the bot receives
	// nothing.
	OnTrack func(*Track)
	// ReceiveVideo also receives cameras and screen shares.
	ReceiveVideo bool
	// OnSpeaking is called when another connection starts or stops speaking.
	OnSpeaking func(Speaker)
	// OnStats is called every second in calls on the Fluxer voice server.
	OnStats func(Stats)
	// OnDisconnect is called when the connection is lost for good. Before that the package rejoins
	// on its own when a new grant can help. It is not called after Leave or Close.
	OnDisconnect func(error)
	// LiveKitOnly never joins a call on the Fluxer voice server, for bots on a network without UDP.
	// Fluxer refuses such calls with fluxer.VoiceE2EERequired.
	LiveKitOnly bool
	// IdentityKey is the long-lived key other members verify in calls on the Fluxer voice server.
	// Without one every connection uses a new key.
	IdentityKey *dave.SigningKey
	// Logger receives warnings about the media connection. Nil uses slog.Default.
	Logger *slog.Logger

	screen bool
}
