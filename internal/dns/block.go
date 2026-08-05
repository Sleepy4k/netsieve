package dns

import (
	"encoding/binary"
	"net"

	"netsieve/internal/blocklist"
)

// blockedAnswerTTL is how long a client may cache a locally blocked answer.
// Short enough that editing a rule takes effect quickly, long enough that a page
// full of ad requests does not re-ask for every element.
const blockedAnswerTTL = 60

// buildBlockedResponse answers a filtered query locally. The query never leaves
// the machine, so a blocked lookup costs no upstream request and no round trip.
//
// ModeZeroIP only has an address to return for A and AAAA questions; any other
// type gets an empty NOERROR answer, which is the correct "this name exists but
// has no such record" response.
func buildBlockedResponse(request []byte, mode blocklist.Mode, qtype uint16) []byte {
	switch mode {
	case blocklist.ModeRefused:
		return buildSyntheticResponse(request, rcodeRefused, nil, 0)
	case blocklist.ModeZeroIP:
		answer, count := zeroAddressAnswer(qtype)
		return buildSyntheticResponse(request, rcodeNoError, answer, count)
	default:
		return buildSyntheticResponse(request, rcodeNXDomain, nil, 0)
	}
}

// zeroAddressAnswer encodes an unspecified-address record whose owner name is
// the compression pointer 0xC00C, which refers to the question at offset 12.
func zeroAddressAnswer(qtype uint16) ([]byte, uint16) {
	var address net.IP
	switch qtype {
	case typeA:
		address = net.IPv4zero.To4()
	case typeAAAA:
		address = net.IPv6zero
	default:
		return nil, 0
	}

	answer := make([]byte, 0, 12+len(address))
	answer = append(answer, 0xc0, 0x0c)
	answer = binary.BigEndian.AppendUint16(answer, qtype)
	answer = binary.BigEndian.AppendUint16(answer, classIN)
	answer = binary.BigEndian.AppendUint32(answer, blockedAnswerTTL)
	answer = binary.BigEndian.AppendUint16(answer, uint16(len(address)))
	answer = append(answer, address...)
	return answer, 1
}

// truncateForUDP enforces the client's advertised UDP payload size. A response
// that does not fit is replaced by an empty one with the TC bit set, which is
// how a client is told to retry over TCP. Sending an oversized datagram instead
// leaves the client waiting for a reply that its stack may drop.
func truncateForUDP(request, response []byte) []byte {
	limit := requestUDPPayloadSize(request)
	if len(response) <= limit || len(response) < dnsHeaderSize {
		return response
	}
	truncated := buildSyntheticResponse(request, int(binary.BigEndian.Uint16(response[2:4])&0x000f), nil, 0)
	if len(truncated) < dnsHeaderSize {
		return response
	}
	flags := binary.BigEndian.Uint16(truncated[2:4]) | flagTruncated
	binary.BigEndian.PutUint16(truncated[2:4], flags)
	return truncated
}
