package fluxer

import (
	"cmp"
	"context"
	"encoding/json"
	"math/rand/v2"
	"runtime"
	"time"
)

const defaultClientName = "fluxer-go"

// IdentifyProperties describes the client in IDENTIFY. An empty OS uses the operating system the
// program runs on, an empty Browser or Device uses fluxer-go.
type IdentifyProperties struct {
	OS      string `json:"os"`
	Browser string `json:"browser"`
	Device  string `json:"device"`
	// E2EECapable tells the other participants of a call that the bot can handle encrypted call
	// media. Fluxer lets a bot join without it, but apps then show the encryption of the call as
	// broken. Set it only when the voice code of the bot uses VoiceServerUpdate.E2EEKey.
	E2EECapable bool `json:"e2ee_capable,omitempty"`
	// Mobile marks the session as mobile when Session.Presence is nil.
	Mobile bool `json:"mobile,omitempty"`
	// Latitude and Longitude are decimal numbers. Set both to sort Ready.RTCRegions by distance.
	Latitude  string `json:"latitude,omitempty"`
	Longitude string `json:"longitude,omitempty"`
}

func (p IdentifyProperties) withDefaults() IdentifyProperties {
	p.OS = cmp.Or(p.OS, runtime.GOOS)
	p.Browser = cmp.Or(p.Browser, defaultClientName)
	p.Device = cmp.Or(p.Device, defaultClientName)
	return p
}

func (s *Session) holdIdentify(data json.RawMessage) {
	var r RateLimited
	if json.Unmarshal(data, &r) != nil || r.Opcode != opIdentify {
		return
	}
	wait := max(seconds(r.RetryAfter), 0)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notBefore = time.Now().Add(wait + rand.N(wait/10+1))
}

func (s *Session) pace(ctx context.Context) error {
	s.mu.Lock()
	wait := time.Until(s.notBefore)
	s.mu.Unlock()
	if err := sleep(ctx, wait); err != nil {
		return err
	}
	if s.Pacer == nil {
		return nil
	}
	return s.Pacer.Wait(ctx)
}
