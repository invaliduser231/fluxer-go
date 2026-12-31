package fluxer_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/invaliduser231/fluxer-go"
)

func decodeEvent[T fluxer.Event](t *testing.T, name, data string) T {
	t.Helper()
	e, err := fluxer.Decode(name, json.RawMessage(data))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	out, ok := e.(T)
	if !ok {
		t.Fatalf("%s decoded to %T", name, e)
	}
	return out
}

func TestVoiceServerUpdateGrants(t *testing.T) {
	shard := 2
	for name, tc := range map[string]struct {
		data string
		want fluxer.VoiceServerUpdate
	}{
		"livekit stage audience": {
			`{"token":"t","endpoint":"wss://lk","connection_id":"c","channel_id":"31","guild_id":"3","e2ee_key":"k","room":"r","shard":2}`,
			fluxer.VoiceServerUpdate{Token: "t", Endpoint: "wss://lk", ConnectionID: "c", ChannelID: "31", GuildID: "3", E2EEKey: "k", Room: "r", Shard: &shard},
		},
		"peer to peer": {
			`{"p2p":true,"ice_servers":[{"urls":["stun:a","stun:b"]}],"connection_id":"c","channel_id":"40"}`,
			fluxer.VoiceServerUpdate{P2P: true, ICEServers: []fluxer.ICEServer{{URLs: []string{"stun:a", "stun:b"}}}, ConnectionID: "c", ChannelID: "40"},
		},
		"fluxer voice": {
			`{"token":"t","endpoint":"wss://fv","fluxer_voice":true,"connection_id":"c","channel_id":"40","guild_id":null,"region_id":"eu","native_desktop":true,
			"media_transport":{"v":1,"hostname":"m.example","quic_port":4433,"quic_tls_authentication":{"mode":"certificate_hash","leaf_certificate_sha256s":["ab"]}}}`,
			fluxer.VoiceServerUpdate{Token: "t", Endpoint: "wss://fv", FluxerVoice: true, ConnectionID: "c", ChannelID: "40", RegionID: "eu", NativeDesktop: true,
				MediaTransport: &fluxer.VoiceMediaTransport{V: 1, Hostname: "m.example", QUICPort: 4433, QUICTLSAuthentication: fluxer.VoiceQUICTLSAuthentication{
					Mode: fluxer.VoiceTLSCertificateHash, LeafCertificateSHA256s: []string{"ab"}}}},
		},
		"fluxer voice server gone": {
			`{"token":"","endpoint":null,"fluxer_voice":true,"connection_id":"c","channel_id":"31","guild_id":"3"}`,
			fluxer.VoiceServerUpdate{FluxerVoice: true, ConnectionID: "c", ChannelID: "31", GuildID: "3"},
		},
	} {
		if got := decodeEvent[*fluxer.VoiceServerUpdate](t, "VOICE_SERVER_UPDATE", tc.data); !reflect.DeepEqual(*got, tc.want) {
			t.Errorf("%s: got %+v", name, *got)
		}
	}
}

func TestVoiceStateFields(t *testing.T) {
	st := decodeEvent[*fluxer.VoiceStateUpdate](t, "VOICE_STATE_UPDATE", `{"guild_id":"3","channel_id":null,"user_id":"7","suppress":true,
		"request_to_speak_timestamp":"2026-12-30T10:00:00.000Z","fluxer_voice":true,"e2ee_capable":true,"p2p":false,"version":5}`)
	if st.ChannelID != "" || !st.Suppress || !st.FluxerVoice || !st.E2EECapable || st.RequestToSpeakTimestamp == nil || st.RequestToSpeakTimestamp.Hour() != 10 {
		t.Errorf("got %+v", st)
	}
}

func TestVoiceStateCommandOptions(t *testing.T) {
	no := false
	data, _ := json.Marshal(fluxer.VoiceStateCommand{ChannelID: "40", FluxerVoice: true, P2P: &no, IsMobile: true,
		ViewerStreamKeys: []string{}, Latitude: "52.5", Longitude: "13.4"})
	want := `{"channel_id":"40","fluxer_voice":true,"guild_id":null,"is_mobile":true,"latitude":"52.5","longitude":"13.4","p2p":false,` +
		`"self_deaf":false,"self_mute":false,"self_stream":false,"self_video":false,"viewer_stream_keys":[]}`
	if string(data) != want {
		t.Errorf("got %s", data)
	}
}

func TestGatewayErrorFluxerVoice(t *testing.T) {
	e := decodeEvent[*fluxer.GatewayError](t, "GATEWAY_ERROR", `{"code":"VOICE_E2EE_REQUIRED","message":"m","fluxer_voice":true}`)
	if e.Code != fluxer.VoiceE2EERequired || !e.FluxerVoice {
		t.Errorf("got %+v", e)
	}
}
