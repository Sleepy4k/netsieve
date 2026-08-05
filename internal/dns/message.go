package dns

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
)

const dnsHeaderSize = 12

type dnsQuestion struct {
	name  string
	type_ uint16
	class uint16
	end   int
}

func firstQuestion(message []byte) (dnsQuestion, error) {
	if len(message) < dnsHeaderSize {
		return dnsQuestion{}, errors.New("DNS message is shorter than its header")
	}
	if binary.BigEndian.Uint16(message[4:6]) == 0 {
		return dnsQuestion{}, errors.New("DNS message contains no questions")
	}

	name, next, err := decodeDNSName(message, dnsHeaderSize)
	if err != nil {
		return dnsQuestion{}, fmt.Errorf("decode DNS question name: %w", err)
	}
	if next+4 > len(message) {
		return dnsQuestion{}, errors.New("DNS question is truncated")
	}
	return dnsQuestion{
		name:  name,
		type_: binary.BigEndian.Uint16(message[next : next+2]),
		class: binary.BigEndian.Uint16(message[next+2 : next+4]),
		end:   next + 4,
	}, nil
}

// decodeDNSName decodes a possibly compressed RFC 1035 name. next is the
// first byte after the name at the original offset, even when pointers are
// followed. Pointer cycles and excessive indirection are rejected.
func decodeDNSName(message []byte, offset int) (name string, next int, err error) {
	if offset < 0 || offset >= len(message) {
		return "", 0, errors.New("name offset is outside the message")
	}

	labels := make([]string, 0, 4)
	visited := make(map[int]struct{})
	position := offset
	next = -1
	wireLength := 1 // terminating root label

	for steps := 0; steps <= len(message); steps++ {
		if position >= len(message) {
			return "", 0, errors.New("name extends beyond the message")
		}
		length := int(message[position])
		switch length & 0xc0 {
		case 0x00:
			position++
			if length == 0 {
				if next < 0 {
					next = position
				}
				if len(labels) == 0 {
					return ".", next, nil
				}
				return strings.Join(labels, "."), next, nil
			}
			if length > 63 || position+length > len(message) {
				return "", 0, errors.New("invalid or truncated DNS label")
			}
			wireLength += length + 1
			if wireLength > 255 {
				return "", 0, errors.New("DNS name exceeds 255 wire bytes")
			}
			labels = append(labels, string(message[position:position+length]))
			position += length
		case 0xc0:
			if position+1 >= len(message) {
				return "", 0, errors.New("truncated DNS compression pointer")
			}
			if next < 0 {
				next = position + 2
			}
			pointer := ((length & 0x3f) << 8) | int(message[position+1])
			if pointer >= len(message) {
				return "", 0, errors.New("DNS compression pointer is outside the message")
			}
			if _, seen := visited[pointer]; seen {
				return "", 0, errors.New("DNS compression pointer loop")
			}
			visited[pointer] = struct{}{}
			position = pointer
		default:
			return "", 0, errors.New("reserved DNS label encoding")
		}
	}
	return "", 0, errors.New("too many DNS name indirections")
}

// qtypeNames is package level because qtypeName runs once per query; building
// the map inside the function rebuilt all eighteen entries on every lookup.
var qtypeNames = map[uint16]string{
	1: "A", 2: "NS", 5: "CNAME", 6: "SOA", 12: "PTR",
	15: "MX", 16: "TXT", 28: "AAAA", 33: "SRV", 35: "NAPTR",
	43: "DS", 46: "RRSIG", 47: "NSEC", 48: "DNSKEY",
	52: "TLSA", 64: "SVCB", 65: "HTTPS", 255: "ANY",
}

func qtypeName(qtype uint16) string {
	if name, ok := qtypeNames[qtype]; ok {
		return name
	}
	return fmt.Sprintf("TYPE%d", qtype)
}

func encodeDNSName(domain string) ([]byte, error) {
	domain = strings.TrimSpace(domain)
	if domain == "" || domain == "." {
		return nil, errors.New("DNS domain must not be empty or the DNS root")
	}
	domain = strings.TrimSuffix(domain, ".")
	labels := strings.Split(domain, ".")
	encoded := make([]byte, 0, len(domain)+2)
	for _, label := range labels {
		if label == "" {
			return nil, errors.New("domain contains an empty label")
		}
		if len(label) > 63 {
			return nil, errors.New("domain label exceeds 63 bytes")
		}
		encoded = append(encoded, byte(len(label)))
		encoded = append(encoded, label...)
	}
	encoded = append(encoded, 0)
	if len(encoded) > 255 {
		return nil, errors.New("domain exceeds 255 wire bytes")
	}
	return encoded, nil
}

func buildQuery(id uint16, domain string, qtype uint16) ([]byte, dnsQuestion, error) {
	name, err := encodeDNSName(domain)
	if err != nil {
		return nil, dnsQuestion{}, err
	}
	message := make([]byte, dnsHeaderSize, dnsHeaderSize+len(name)+4)
	binary.BigEndian.PutUint16(message[0:2], id)
	binary.BigEndian.PutUint16(message[2:4], 0x0100) // recursion desired
	binary.BigEndian.PutUint16(message[4:6], 1)
	message = append(message, name...)
	message = binary.BigEndian.AppendUint16(message, qtype)
	message = binary.BigEndian.AppendUint16(message, 1) // IN
	question, err := firstQuestion(message)
	return message, question, err
}

func validateDNSResponse(request, response []byte) (int, error) {
	if len(request) < dnsHeaderSize || len(response) < dnsHeaderSize {
		return 0, errors.New("DNS response is shorter than its header")
	}
	if binary.BigEndian.Uint16(response[0:2]) != binary.BigEndian.Uint16(request[0:2]) {
		return 0, errors.New("DNS response transaction ID does not match")
	}
	requestFlags := binary.BigEndian.Uint16(request[2:4])
	responseFlags := binary.BigEndian.Uint16(response[2:4])
	if responseFlags&0x8000 == 0 {
		return 0, errors.New("DNS payload is not a response")
	}
	if responseFlags&0x7800 != requestFlags&0x7800 {
		return 0, errors.New("DNS response opcode does not match")
	}

	want, err := firstQuestion(request)
	if err != nil {
		return 0, fmt.Errorf("invalid DNS request: %w", err)
	}
	got, err := firstQuestion(response)
	if err != nil {
		return 0, fmt.Errorf("invalid DNS response question: %w", err)
	}
	if !strings.EqualFold(strings.TrimSuffix(got.name, "."), strings.TrimSuffix(want.name, ".")) ||
		got.type_ != want.type_ || got.class != want.class {
		return 0, errors.New("DNS response question does not match")
	}
	return int(responseFlags & 0x000f), nil
}

// RFC 1035 response codes NetSieve generates locally.
const (
	rcodeNoError  = 0
	rcodeServFail = 2
	rcodeNXDomain = 3
	rcodeRefused  = 5
)

// buildSyntheticResponse echoes a request's header and question and applies the
// supplied response code and answer section. Every locally generated
// answer — upstream failures and blocklist hits alike — goes through here so the
// header flags and section counts can only be written one way.
//
// answers must encode answerCount records whose owner name is the compression
// pointer 0xC00C, which refers to the question name at offset 12.
func buildSyntheticResponse(request []byte, rcode int, answers []byte, answerCount uint16) []byte {
	if len(request) < dnsHeaderSize {
		return nil
	}
	response := append([]byte(nil), request[:dnsHeaderSize]...)
	questionCount := uint16(0)
	if question, err := firstQuestion(request); err == nil {
		// Preserve the original wire question when it is self-contained. A
		// compressed name can point outside the copied bytes, so omit it instead
		// of returning a response with a dangling compression pointer.
		if question.end <= len(request) && !nameUsesCompression(request, dnsHeaderSize) {
			response = append(response, request[dnsHeaderSize:question.end]...)
			questionCount = 1
		}
	}
	if questionCount == 0 {
		// Without an echoed question the 0xC00C owner pointers in answers would
		// dangle, so the answer section is dropped with it.
		answers, answerCount = nil, 0
	}
	response = append(response, answers...)

	requestFlags := binary.BigEndian.Uint16(request[2:4])
	flags := uint16(0x8000|0x0080) | uint16(rcode)&0x000f // response, recursion available
	flags |= requestFlags & (0x7800 | 0x0100 | 0x0010)    // opcode, RD, CD
	binary.BigEndian.PutUint16(response[2:4], flags)
	binary.BigEndian.PutUint16(response[4:6], questionCount)
	binary.BigEndian.PutUint16(response[6:8], answerCount)
	binary.BigEndian.PutUint16(response[8:10], 0)
	binary.BigEndian.PutUint16(response[10:12], 0)
	return response
}

func buildServerFailure(request []byte) []byte {
	return buildSyntheticResponse(request, rcodeServFail, nil, 0)
}

func nameUsesCompression(message []byte, offset int) bool {
	for offset < len(message) {
		length := int(message[offset])
		if length&0xc0 == 0xc0 {
			return true
		}
		if length == 0 || length&0xc0 != 0 {
			return false
		}
		offset += length + 1
	}
	return false
}
