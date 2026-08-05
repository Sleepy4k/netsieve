package dns

import (
	"encoding/binary"
	"errors"

	"netsieve/internal/config"
)

// Resource record types NetSieve inspects directly.
const (
	typeA    uint16 = 1
	typeSOA  uint16 = 6
	typeAAAA uint16 = 28
	typeOPT  uint16 = 41

	classIN uint16 = 1

	// flagTruncated marks a response the client must retry over TCP.
	flagTruncated = 0x0200
	// dnssecOKBit is the DO bit in an OPT record's TTL field.
	dnssecOKBit = 1 << 15
)

// recordTTL is one resource record's TTL field: where it lives in the message
// and what it currently says. Keeping the offset lets a cached response be
// served with a decremented TTL instead of a stale one.
type recordTTL struct {
	offset int
	ttl    uint32
}

// messageRecords is the parsed record structure of a response.
type messageRecords struct {
	ttls []recordTTL
	// minimumTTL is the smallest TTL across all non-OPT records, which bounds
	// how long the whole response may be cached.
	minimumTTL uint32
	// soaMinimum is the MINIMUM field of an authority-section SOA record, which
	// RFC 2308 defines as the negative-caching lifetime.
	soaMinimum uint32
	answers    uint16
	dnssecOK   bool
	truncated  bool
}

// skipName advances past a name. A compression pointer terminates a name, so no
// pointer is ever followed here.
func skipName(message []byte, offset int) (int, error) {
	for offset < len(message) {
		length := int(message[offset])
		switch length & 0xc0 {
		case 0x00:
			if length == 0 {
				return offset + 1, nil
			}
			offset += length + 1
		case 0xc0:
			if offset+1 >= len(message) {
				return 0, errors.New("truncated DNS compression pointer")
			}
			return offset + 2, nil
		default:
			return 0, errors.New("reserved DNS label encoding")
		}
	}
	return 0, errors.New("DNS name extends beyond the message")
}

// parseRecords walks every section of a message and collects what caching needs
// to decide: the record TTLs, the negative-caching lifetime, and whether the
// requester asked for DNSSEC records.
func parseRecords(message []byte) (messageRecords, error) {
	if len(message) < dnsHeaderSize {
		return messageRecords{}, errors.New("DNS message is shorter than its header")
	}
	result := messageRecords{
		answers:   binary.BigEndian.Uint16(message[6:8]),
		truncated: binary.BigEndian.Uint16(message[2:4])&flagTruncated != 0,
	}
	questions := int(binary.BigEndian.Uint16(message[4:6]))
	authority := int(binary.BigEndian.Uint16(message[8:10]))
	total := int(result.answers) + authority + int(binary.BigEndian.Uint16(message[10:12]))

	offset := dnsHeaderSize
	for range questions {
		next, err := skipName(message, offset)
		if err != nil {
			return messageRecords{}, err
		}
		if next+4 > len(message) {
			return messageRecords{}, errors.New("DNS question is truncated")
		}
		offset = next + 4
	}

	result.ttls = make([]recordTTL, 0, total)
	for index := range total {
		next, err := skipName(message, offset)
		if err != nil {
			return messageRecords{}, err
		}
		if next+10 > len(message) {
			return messageRecords{}, errors.New("DNS record header is truncated")
		}
		recordType := binary.BigEndian.Uint16(message[next : next+2])
		ttlOffset := next + 4
		ttl := binary.BigEndian.Uint32(message[ttlOffset : ttlOffset+4])
		dataLength := int(binary.BigEndian.Uint16(message[next+8 : next+10]))
		data := next + 10
		if data+dataLength > len(message) {
			return messageRecords{}, errors.New("DNS record data is truncated")
		}

		switch {
		case recordType == typeOPT:
			// An OPT record's TTL field carries the extended rcode, version, and
			// flags rather than a lifetime, so it is never rewritten or used to
			// bound caching.
			result.dnssecOK = ttl&dnssecOKBit != 0
		default:
			result.ttls = append(result.ttls, recordTTL{offset: ttlOffset, ttl: ttl})
			if result.minimumTTL == 0 || ttl < result.minimumTTL {
				result.minimumTTL = ttl
			}
			inAuthority := index >= int(result.answers) && index < int(result.answers)+authority
			if recordType == typeSOA && inAuthority && dataLength >= 4 {
				result.soaMinimum = binary.BigEndian.Uint32(message[data+dataLength-4 : data+dataLength])
			}
		}
		offset = data + dataLength
	}
	return result, nil
}

// requestDNSSECOK reports whether a request advertised the DNSSEC OK bit.
// Responses differ with it, so it is part of the cache key.
func requestDNSSECOK(request []byte) bool {
	records, err := parseRecords(request)
	if err != nil {
		return false
	}
	return records.dnssecOK
}

// requestUDPPayloadSize returns the response size the client advertised through
// EDNS0, or 512 when it sent no OPT record (RFC 1035's limit).
func requestUDPPayloadSize(request []byte) int {
	const withoutEDNS = 512
	if len(request) < dnsHeaderSize {
		return withoutEDNS
	}
	size := ednsPayloadSize(request)
	if size < withoutEDNS {
		return withoutEDNS
	}
	if size > config.MaxDNSMessageSize {
		return config.MaxDNSMessageSize
	}
	return size
}

// ednsPayloadSize finds the OPT record and reads its class field, which EDNS0
// redefines as the requester's UDP payload size.
func ednsPayloadSize(request []byte) int {
	questions := int(binary.BigEndian.Uint16(request[4:6]))
	total := int(binary.BigEndian.Uint16(request[6:8])) +
		int(binary.BigEndian.Uint16(request[8:10])) +
		int(binary.BigEndian.Uint16(request[10:12]))

	offset := dnsHeaderSize
	for range questions {
		next, err := skipName(request, offset)
		if err != nil || next+4 > len(request) {
			return 0
		}
		offset = next + 4
	}
	for range total {
		next, err := skipName(request, offset)
		if err != nil || next+10 > len(request) {
			return 0
		}
		if binary.BigEndian.Uint16(request[next:next+2]) == typeOPT {
			return int(binary.BigEndian.Uint16(request[next+2 : next+4]))
		}
		dataLength := int(binary.BigEndian.Uint16(request[next+8 : next+10]))
		offset = next + 10 + dataLength
		if offset > len(request) {
			return 0
		}
	}
	return 0
}
