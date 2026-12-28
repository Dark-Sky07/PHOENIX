package smartdns

import (
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"time"
)

const (
	// TypeA is an IPv4 DNS address record type.
	TypeA uint16 = 1
	// TypeAAAA is an IPv6 DNS address record type.
	TypeAAAA uint16 = 28
	// ClassIN is the Internet DNS class.
	ClassIN uint16 = 1

	// RCodeNoError indicates success.
	RCodeNoError byte = 0
	// RCodeFormErr indicates a malformed query.
	RCodeFormErr byte = 1
	// RCodeServFail indicates an upstream failure.
	RCodeServFail byte = 2
	// RCodeRefused indicates an unauthorized query.
	RCodeRefused byte = 5
)

// DNSQuestion represents the first question entry in a DNS packet.
type DNSQuestion struct {
	Name   string
	QType  uint16
	QClass uint16
	EndOff int
}

// DNSHeader holds the parsed 12-byte RFC 1035 header fields.
type DNSHeader struct {
	ID      uint16
	Flags   uint16
	QDCount uint16
	ANCount uint16
	NSCount uint16
	ARCount uint16
}

var (
	// ErrShortPacket indicates a truncated DNS wire message.
	ErrShortPacket = errors.New("dns packet too short")
	// ErrBadName indicates a malformed or looping DNS domain name.
	ErrBadName = errors.New("invalid dns name")
)

// ParseHeader decodes the fixed 12-byte RFC 1035 header.
func ParseHeader(pkt []byte) (DNSHeader, error) {
	if len(pkt) < 12 {
		return DNSHeader{}, ErrShortPacket
	}
	return DNSHeader{
		ID:      binary.BigEndian.Uint16(pkt[0:2]),
		Flags:   binary.BigEndian.Uint16(pkt[2:4]),
		QDCount: binary.BigEndian.Uint16(pkt[4:6]),
		ANCount: binary.BigEndian.Uint16(pkt[6:8]),
		NSCount: binary.BigEndian.Uint16(pkt[8:10]),
		ARCount: binary.BigEndian.Uint16(pkt[10:12]),
	}, nil
}

// ParseFirstQuestion parses the first question from a DNS wire message.
func ParseFirstQuestion(pkt []byte) (DNSHeader, DNSQuestion, error) {
	hdr, err := ParseHeader(pkt)
	if err != nil {
		return DNSHeader{}, DNSQuestion{}, err
	}
	if hdr.QDCount == 0 {
		return hdr, DNSQuestion{}, ErrShortPacket
	}
	name, off, err := decodeName(pkt, 12)
	if err != nil {
		return hdr, DNSQuestion{}, err
	}
	if off+4 > len(pkt) {
		return hdr, DNSQuestion{}, ErrShortPacket
	}
	q := DNSQuestion{
		Name:   strings.ToLower(strings.TrimSuffix(name, ".")),
		QType:  binary.BigEndian.Uint16(pkt[off : off+2]),
		QClass: binary.BigEndian.Uint16(pkt[off+2 : off+4]),
		EndOff: off + 4,
	}
	return hdr, q, nil
}

func decodeName(pkt []byte, start int) (string, int, error) {
	var parts []string
	off := start
	nextOff := -1
	jumped := 0
	for {
		if off >= len(pkt) {
			return "", 0, ErrShortPacket
		}
		l := int(pkt[off])
		if l == 0 {
			if nextOff < 0 {
				nextOff = off + 1
			}
			break
		}
		if (l & 0xC0) == 0xC0 {
			if off+1 >= len(pkt) {
				return "", 0, ErrShortPacket
			}
			ptr := ((l & 0x3F) << 8) | int(pkt[off+1])
			if ptr >= len(pkt) {
				return "", 0, ErrBadName
			}
			if nextOff < 0 {
				nextOff = off + 2
			}
			off = ptr
			jumped++
			if jumped > 16 {
				return "", 0, ErrBadName
			}
			continue
		}
		if (l & 0xC0) != 0 {
			return "", 0, ErrBadName
		}
		off++
		if off+l > len(pkt) {
			return "", 0, ErrShortPacket
		}
		parts = append(parts, string(pkt[off:off+l]))
		off += l
		if len(parts) > 128 {
			return "", 0, ErrBadName
		}
	}
	return strings.Join(parts, "."), nextOff, nil
}

// BuildAddressResponse crafts an RFC 1035 A or AAAA response pointing to ip.
func BuildAddressResponse(query []byte, q DNSQuestion, ip net.IP, ttl uint32) ([]byte, error) {
	hdr, err := ParseHeader(query)
	if err != nil {
		return nil, err
	}
	var rdata []byte
	var rtype uint16
	if q.QType == TypeA {
		v4 := ip.To4()
		if v4 == nil {
			return BuildEmptyNoError(query, q)
		}
		rdata = v4
		rtype = TypeA
	} else if q.QType == TypeAAAA {
		v16 := ip.To16()
		if v16 == nil || ip.To4() != nil {
			return BuildEmptyNoError(query, q)
		}
		rdata = v16
		rtype = TypeAAAA
	} else {
		return BuildEmptyNoError(query, q)
	}
	if q.EndOff > len(query) || q.EndOff < 12 {
		return nil, ErrShortPacket
	}
	out := make([]byte, q.EndOff, q.EndOff+16+len(rdata))
	copy(out, query[:q.EndOff])
	// Preserve RD bit; set QR=1, RA=1, RCODE=0.
	rd := hdr.Flags & 0x0100
	flags := uint16(0x8080) | rd
	binary.BigEndian.PutUint16(out[0:2], hdr.ID)
	binary.BigEndian.PutUint16(out[2:4], flags)
	binary.BigEndian.PutUint16(out[4:6], 1)
	binary.BigEndian.PutUint16(out[6:8], 1)
	binary.BigEndian.PutUint16(out[8:10], 0)
	binary.BigEndian.PutUint16(out[10:12], 0)

	// Answer: name pointer to offset 12 (0xC00C)
	var ans [12]byte
	binary.BigEndian.PutUint16(ans[0:2], 0xC00C)
	binary.BigEndian.PutUint16(ans[2:4], rtype)
	binary.BigEndian.PutUint16(ans[4:6], ClassIN)
	binary.BigEndian.PutUint32(ans[6:10], ttl)
	binary.BigEndian.PutUint16(ans[10:12], uint16(len(rdata)))
	out = append(out, ans[:]...)
	out = append(out, rdata...)
	return out, nil
}

// BuildEmptyNoError crafts a NODATA (NOERROR, ANCOUNT=0) response.
func BuildEmptyNoError(query []byte, q DNSQuestion) ([]byte, error) {
	hdr, err := ParseHeader(query)
	if err != nil {
		return nil, err
	}
	if q.EndOff > len(query) || q.EndOff < 12 {
		return nil, ErrShortPacket
	}
	out := make([]byte, q.EndOff)
	copy(out, query[:q.EndOff])
	rd := hdr.Flags & 0x0100
	binary.BigEndian.PutUint16(out[2:4], uint16(0x8080)|rd)
	binary.BigEndian.PutUint16(out[4:6], 1)
	binary.BigEndian.PutUint16(out[6:8], 0)
	binary.BigEndian.PutUint16(out[8:10], 0)
	binary.BigEndian.PutUint16(out[10:12], 0)
	return out, nil
}

// BuildRCodeResponse crafts an error DNS response preserving query ID.
func BuildRCodeResponse(query []byte, rcode byte) []byte {
	var id uint16
	var rd uint16
	if len(query) >= 4 {
		id = binary.BigEndian.Uint16(query[0:2])
		rd = binary.BigEndian.Uint16(query[2:4]) & 0x0100
	}
	out := make([]byte, 12)
	binary.BigEndian.PutUint16(out[0:2], id)
	binary.BigEndian.PutUint16(out[2:4], uint16(0x8080)|rd|uint16(rcode&0x0F))
	return out
}

// ExtractMinTTL inspects answer records and returns a clamped cache TTL.
func ExtractMinTTL(resp []byte, maxTTL time.Duration) time.Duration {
	hdr, err := ParseHeader(resp)
	if err != nil || hdr.ANCount == 0 {
		return 15 * time.Second
	}
	off := 12
	for i := 0; i < int(hdr.QDCount); i++ {
		_, next, err := decodeName(resp, off)
		if err != nil || next+4 > len(resp) {
			return 15 * time.Second
		}
		off = next + 4
	}
	minTTL := uint32(0)
	found := false
	for i := 0; i < int(hdr.ANCount); i++ {
		_, next, err := decodeName(resp, off)
		if err != nil || next+10 > len(resp) {
			break
		}
		ttl := binary.BigEndian.Uint32(resp[next+4 : next+8])
		rdlen := int(binary.BigEndian.Uint16(resp[next+8 : next+10]))
		off = next + 10 + rdlen
		if off > len(resp) {
			break
		}
		if !found || ttl < minTTL {
			minTTL = ttl
			found = true
		}
	}
	if !found || minTTL < 10 {
		return 10 * time.Second
	}
	d := time.Duration(minTTL) * time.Second
	if maxTTL > 0 && d > maxTTL {
		return maxTTL
	}
	return d
}

// EncodeQuery builds a minimal RFC 1035 DNS query packet (useful for tests/probes).
func EncodeQuery(id uint16, name string, qtype uint16) []byte {
	name = strings.Trim(strings.ToLower(strings.TrimSpace(name)), ".")
	buf := make([]byte, 12, 64)
	binary.BigEndian.PutUint16(buf[0:2], id)
	binary.BigEndian.PutUint16(buf[2:4], 0x0100) // RD=1
	binary.BigEndian.PutUint16(buf[4:6], 1)      // QDCOUNT=1
	if name != "" {
		for _, label := range strings.Split(name, ".") {
			if len(label) == 0 || len(label) > 63 {
				continue
			}
			buf = append(buf, byte(len(label)))
			buf = append(buf, label...)
		}
	}
	buf = append(buf, 0)
	var tail [4]byte
	binary.BigEndian.PutUint16(tail[0:2], qtype)
	binary.BigEndian.PutUint16(tail[2:4], ClassIN)
	buf = append(buf, tail[:]...)
	return buf
}
