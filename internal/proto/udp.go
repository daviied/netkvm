package proto

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"errors"
)

// Wi-Fi mode: mouse motion and wheel are also sent over UDP, encrypted with
// AES-256-GCM using a per-session key that the host sends inside the TLS
// connection. Each packet carries the running totals of motion since the
// session started, plus a sequence number. A lost packet is repaired by the
// next one, so no motion is lost and nothing is ever retransmitted late.

// Motion holds running totals since the session started.
type Motion struct {
	X, Y, WV, WH int64
}

const (
	udpPing   = 0x01 // client -> host: [type][session u64][seq u64][tag]
	udpMotion = 0x02 // host -> client: [type][seq u64][sealed 32 bytes + tag]
)

var errPacket = errors.New("bad packet")

func NewAEAD(key []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func nonce(dir byte, seq uint64) []byte {
	n := make([]byte, 12)
	n[0] = dir
	binary.BigEndian.PutUint64(n[4:], seq)
	return n
}

func (m Motion) bytes() []byte {
	b := make([]byte, 32)
	binary.BigEndian.PutUint64(b, uint64(m.X))
	binary.BigEndian.PutUint64(b[8:], uint64(m.Y))
	binary.BigEndian.PutUint64(b[16:], uint64(m.WV))
	binary.BigEndian.PutUint64(b[24:], uint64(m.WH))
	return b
}

func motionFrom(b []byte) Motion {
	return Motion{
		X:  int64(binary.BigEndian.Uint64(b)),
		Y:  int64(binary.BigEndian.Uint64(b[8:])),
		WV: int64(binary.BigEndian.Uint64(b[16:])),
		WH: int64(binary.BigEndian.Uint64(b[24:])),
	}
}

// SealMotion builds a host->client motion packet.
func SealMotion(a cipher.AEAD, seq uint64, m Motion) []byte {
	hdr := make([]byte, 9)
	hdr[0] = udpMotion
	binary.BigEndian.PutUint64(hdr[1:], seq)
	return a.Seal(hdr, nonce('H', seq), m.bytes(), hdr)
}

// OpenMotion parses and authenticates a motion packet.
func OpenMotion(a cipher.AEAD, p []byte) (uint64, Motion, error) {
	if len(p) < 9 || p[0] != udpMotion {
		return 0, Motion{}, errPacket
	}
	seq := binary.BigEndian.Uint64(p[1:])
	pt, err := a.Open(nil, nonce('H', seq), p[9:], p[:9])
	if err != nil || len(pt) != 32 {
		return 0, Motion{}, errPacket
	}
	return seq, motionFrom(pt), nil
}

// SealPing builds a client->host registration/keepalive packet.
func SealPing(a cipher.AEAD, session, seq uint64) []byte {
	hdr := make([]byte, 17)
	hdr[0] = udpPing
	binary.BigEndian.PutUint64(hdr[1:], session)
	binary.BigEndian.PutUint64(hdr[9:], seq)
	return a.Seal(hdr, nonce('C', seq), nil, hdr)
}

// PingSession returns the session id of a ping packet (before verifying it).
func PingSession(p []byte) (uint64, bool) {
	if len(p) < 17 || p[0] != udpPing {
		return 0, false
	}
	return binary.BigEndian.Uint64(p[1:]), true
}

// OpenPing verifies a ping packet and returns its sequence number.
func OpenPing(a cipher.AEAD, p []byte) (uint64, error) {
	if len(p) < 17 || p[0] != udpPing {
		return 0, errPacket
	}
	seq := binary.BigEndian.Uint64(p[9:])
	if _, err := a.Open(nil, nonce('C', seq), p[17:], p[:17]); err != nil {
		return 0, err
	}
	return seq, nil
}

// SyncFrame (TCP) carries the motion state so a click is never applied before
// the motion that came before it.
func SyncFrame(seq uint64, m Motion) []byte {
	p := make([]byte, 8, 40)
	binary.BigEndian.PutUint64(p, seq)
	return Frame(MsgMotionSync, append(p, m.bytes()...))
}

func ParseSync(p []byte) (uint64, Motion, bool) {
	if len(p) < 40 {
		return 0, Motion{}, false
	}
	return binary.BigEndian.Uint64(p), motionFrom(p[8:]), true
}
