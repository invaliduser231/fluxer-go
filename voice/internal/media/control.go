package media

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"

	"github.com/quic-go/quic-go/quicvarint"
)

const (
	controlKeyframe    = 0x03
	controlClientSetup = 0x04
	controlServerSetup = 0x05
	controlEarlySetup  = 0x06

	controlLenMax = 4096

	tokenLen         = 32
	earlyTokenLenMax = 3072
)

const (
	capKeyframeStream = 1 << 1
	capAudioLevel     = 1 << 2
	capAudioRED       = 1 << 3
	capDownlinkProbes = 1 << 4
	capVideoFEC       = 1 << 5

	capsRequired = capKeyframeStream | capAudioLevel | capAudioRED
	capsOffered  = capsRequired | capDownlinkProbes | capVideoFEC
)

var errControl = errors.New("media: malformed control message")

func setupMessage(cfg *TransportConfig) ([]byte, error) {
	if e := cfg.Early; e != nil {
		if len(e.Token) == 0 || len(e.Token) > earlyTokenLenMax {
			return nil, errors.New("media: the voice token must have 1 to 3072 bytes")
		}
		body := quicvarint.Append([]byte{controlEarlySetup}, capsOffered)
		body = append(body, e.Binding[:]...)
		body = quicvarint.Append(body, uint64(len(e.Token)))
		return frameControl(append(body, e.Token...)), nil
	}
	if len(cfg.Token) != tokenLen {
		return nil, errors.New("media: the connect token must have 32 bytes")
	}
	body := quicvarint.Append([]byte{controlClientSetup}, capsOffered)
	body = quicvarint.Append(body, tokenLen)
	return frameControl(append(body, cfg.Token...)), nil
}

func keyframeMessage(ssrc uint32) []byte {
	return frameControl(binary.BigEndian.AppendUint32([]byte{controlKeyframe}, ssrc))
}

func frameControl(body []byte) []byte {
	return append(quicvarint.Append(nil, uint64(len(body))), body...)
}

func readControl(r *bufio.Reader) ([]byte, error) {
	n, err := quicvarint.Read(r)
	if err != nil {
		return nil, err
	}
	if n == 0 || n > controlLenMax {
		return nil, errControl
	}
	body := make([]byte, n)
	_, err = io.ReadFull(r, body)
	return body, err
}

func parseServerSetup(body []byte) (uint64, error) {
	if body[0] != controlServerSetup {
		return 0, errControl
	}
	caps, n, err := quicvarint.Parse(body[1:])
	if err != nil || n != len(body)-1 {
		return 0, errControl
	}
	if caps&capsRequired != capsRequired || caps&^uint64(capsOffered) != 0 {
		return 0, errors.New("media: the server selected capabilities that do not match the offer")
	}
	return caps, nil
}
