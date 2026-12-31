package media

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
)

const alpn = "flx-voice-1"

var errCertificate = errors.New("media: the server certificate matches none of the announced hashes")

func (cfg *TransportConfig) tls() (*tls.Config, error) {
	conf := &tls.Config{
		MinVersion: tls.VersionTLS13,
		NextProtos: []string{alpn},
		ServerName: cfg.serverName(),
		RootCAs:    cfg.roots,
	}
	switch cfg.Auth.Mode {
	case AuthWebPKI:
		return conf, nil
	case AuthCertificateHash:
	default:
		return nil, fmt.Errorf("media: unknown TLS authentication mode %q", cfg.Auth.Mode)
	}
	if n := len(cfg.Auth.LeafSHA256); n < 1 || n > 2 {
		return nil, fmt.Errorf("media: got %d certificate hashes, want 1 or 2", n)
	}
	var hashes [][sha256.Size]byte
	for _, s := range cfg.Auth.LeafSHA256 {
		raw, err := hex.DecodeString(s)
		if err != nil || len(raw) != sha256.Size {
			return nil, errors.New("media: malformed certificate hash")
		}
		hashes = append(hashes, [sha256.Size]byte(raw))
	}
	// The chain is not verified because the announced hash replaces it. The handshake still
	// proves that the server holds the key of the leaf certificate.
	conf.InsecureSkipVerify = true
	conf.VerifyConnection = func(state tls.ConnectionState) error {
		if len(state.PeerCertificates) == 0 || !slices.Contains(hashes, sha256.Sum256(state.PeerCertificates[0].Raw)) {
			return errCertificate
		}
		return nil
	}
	return conf, nil
}
