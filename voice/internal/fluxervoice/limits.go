package fluxervoice

import "encoding/json"

// Limits is what the voice server lets this connection send, and why it changed.
type Limits struct {
	Revision int    `json:"revision"`
	Reason   string `json:"reason"`
	Mode     string `json:"mode"`
	GraceMS  int    `json:"grace_ms"`
	Sources  []struct {
		Source string  `json:"source"`
		SSRC   uint32  `json:"ssrc"`
		Active bool    `json:"active"`
		Layers []Layer `json:"layers"`
	} `json:"sources"`
	Audio struct {
		Microphone  int `json:"mic_max_bitrate"`
		ScreenAudio int `json:"screen_audio_max_bitrate"`
	} `json:"audio"`
}

func (c *Conn) onLimits(d json.RawMessage) error {
	var l Limits
	if err := json.Unmarshal(d, &l); err != nil {
		return err
	}
	c.mu.Lock()
	c.sending.limits = map[uint32]bool{}
	for _, src := range l.Sources {
		for _, layer := range src.Layers {
			c.sending.limits[layer.SSRC] = !layer.Active
			for i := range c.ready.Streams {
				if c.ready.Streams[i].SSRC == layer.SSRC {
					c.ready.Streams[i].MaxBitrate = layer.MaxBitrate
					c.ready.Streams[i].MaxFramerate = layer.MaxFramerate
					c.ready.Streams[i].MaxResolution = layer.MaxResolution
				}
			}
		}
	}
	err := c.applyLayers()
	video, sending := c.videoState(), c.sending.video
	c.mu.Unlock()
	c.events.Limits(l)
	if sending {
		c.send(outgoing{op: opVideo, d: video}, false)
	}
	c.send(outgoing{op: opLimitsACK, d: map[string]any{"revision": l.Revision, "applied": true, "layers": []any{}}}, true)
	return err
}
