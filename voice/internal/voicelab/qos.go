package voicelab

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"maps"
)

const qosDomain = "fluxer-voice-qos-v1\x00"

// QoS completes a quality limit claim with the version and digest the server checks. The keys are
// the short ones of the claim: k for the camera and s for the screen, with b for the bitrate and f
// for the frame rate, st for limits that change at a Unix time in milliseconds and u for the first of those times.
func QoS(limits map[string]any) map[string]any {
	claim := map[string]any{"v": 1, "ver": []int{1, 1}, "c": 1, "m": "e", "t": "p", "r": "d"}
	maps.Copy(claim, limits)
	content := maps.Clone(claim)
	delete(content, "ver")
	delete(content, "dg")
	body, _ := json.Marshal(content)
	sum := sha256.Sum256(append([]byte(qosDomain), body...))
	claim["dg"] = base64.RawURLEncoding.EncodeToString(sum[:16])
	return claim
}
