package transport

import "crypto/sha256"

const DeviceTunnelPath = "/api/runtime-nodes/tunnel"

// The proof admits one WebSocket to the local mTLS listener. It never replaces
// TLS authentication or authorizes a request on the inner connection.
type TunnelProof struct {
	ID        string `json:"id"`
	Signature []byte `json:"signature"`
}

func TunnelDigest(id string, challenge []byte) [32]byte {
	return sha256.Sum256(append([]byte("zakura-device-tunnel-v1\x00"+id+"\x00"), challenge...))
}
