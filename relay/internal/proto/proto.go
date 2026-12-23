// Package proto holds the wire format shared by the relay server and the phone client.
//
// Handshake, over a TLS connection to the relay's control host with ALPN TunnelALPN:
//
//	phone -> relay  Hello{V:1, Pub}
//	relay -> phone  Challenge{Nonce}
//	phone -> relay  Proof{Sig: ed25519(SignedMessage(nonce, controlHost))}
//	relay -> phone  Welcome{Host} or Welcome{Error}
//
// After Welcome the connection carries a yamux session. The relay opens one stream
// per incoming public connection and writes the raw TLS bytes into it; the phone
// terminates TLS itself, so the relay never sees plaintext.
package proto

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// TunnelALPN is the ALPN protocol a phone uses to open a tunnel.
const TunnelALPN = "secondphone-tunnel/1"

// Version is the handshake version.
const Version = 1

// MaxLine bounds one handshake message.
const MaxLine = 4096

type Hello struct {
	V   int    `json:"v"`
	Pub []byte `json:"pub"`
}

type Challenge struct {
	Nonce []byte `json:"nonce"`
}

type Proof struct {
	Sig []byte `json:"sig"`
}

type Welcome struct {
	Host  string `json:"host,omitempty"`
	Error string `json:"error,omitempty"`
}

// SignedMessage is what the phone signs. Binding the control host stops a proof
// for one relay from being replayed against another.
func SignedMessage(nonce []byte, controlHost string) []byte {
	m := []byte("secondphone-relay-v1\x00" + strings.ToLower(controlHost) + "\x00")
	return append(m, nonce...)
}

// DeviceID derives the public subdomain label from a device public key.
// 26 lowercase base32 characters (130 bits) — a valid DNS label, not guessable.
func DeviceID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	s := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:])
	return strings.ToLower(s[:26])
}

// WriteMsg writes one JSON message followed by a newline.
func WriteMsg(w io.Writer, v any) error { return WriteMsgMax(w, v, MaxLine) }

// WriteMsgMax is WriteMsg with another bound than MaxLine.
func WriteMsgMax(w io.Writer, v any, limit int) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(b) >= limit {
		return errors.New("message too large")
	}
	_, err = w.Write(append(b, '\n'))
	return err
}

// ReadMsg reads one newline-terminated JSON message, byte by byte so nothing
// past the newline is consumed (the yamux session starts right after).
func ReadMsg(r io.Reader, v any) error { return ReadMsgMax(r, v, MaxLine) }

// ReadMsgMax is ReadMsg with another bound than MaxLine.
func ReadMsgMax(r io.Reader, v any, limit int) error {
	buf := make([]byte, 0, 256)
	one := make([]byte, 1)
	for {
		if _, err := io.ReadFull(r, one); err != nil {
			return err
		}
		if one[0] == '\n' {
			break
		}
		buf = append(buf, one[0])
		if len(buf) >= limit {
			return errors.New("message too large")
		}
	}
	return json.Unmarshal(buf, v)
}
