package realm

import "encoding/binary"

// Discovery datagrams carry the sender's session ID so the server can record
// the NAT mapping of the client's game socket.
const (
	discoveryMarker = 0x20
	// DiscoverySize is the marker and one encrypted 32-byte block pair.
	DiscoverySize = 4 + 32
	// SessionIDLength is the number of characters in a session ID.
	SessionIDLength = 16
)

// ParseDiscovery returns the session ID a discovery datagram names. Upstream
// DiscoveryServer::ProcessPacket reads the same layout.
func ParseDiscovery(datagram []byte) (string, bool) {
	if len(datagram) < DiscoverySize || binary.LittleEndian.Uint32(datagram) != discoveryMarker {
		return "", false
	}
	plain := Decrypt(datagram[4:DiscoverySize])
	zero := true
	for _, b := range plain {
		if b != 0 {
			zero = false
			break
		}
	}
	if zero {
		return "", false
	}
	return decodeUTF16(plain), true
}

// DiscoveryDatagram builds the datagram a client sends for sessionID.
func DiscoveryDatagram(sessionID string) []byte {
	plain := make([]byte, 32)
	copy(plain, encodeUTF16(sessionID))
	out := binary.LittleEndian.AppendUint32(nil, discoveryMarker)
	return append(out, Encrypt(plain)...)
}
