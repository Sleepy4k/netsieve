package dns

import (
	"encoding/binary"
	"testing"
)

func TestFirstQuestionDecodesCompressedName(t *testing.T) {
	message, _, err := buildQuery(7, "example.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	// Put a second question at the end whose name points to the first name.
	binary.BigEndian.PutUint16(message[4:6], 2)
	message = append(message, 0xc0, dnsHeaderSize, 0, 28, 0, 1)
	name, next, err := decodeDNSName(message, len(message)-6)
	if err != nil {
		t.Fatalf("decodeDNSName: %v", err)
	}
	if name != "example.com" {
		t.Fatalf("name = %q, want example.com", name)
	}
	if next != len(message)-4 {
		t.Fatalf("next = %d, want %d", next, len(message)-4)
	}
}

func TestDecodeDNSNameRejectsPointerLoop(t *testing.T) {
	message := make([]byte, dnsHeaderSize+2)
	message[dnsHeaderSize] = 0xc0
	message[dnsHeaderSize+1] = dnsHeaderSize
	if _, _, err := decodeDNSName(message, dnsHeaderSize); err == nil {
		t.Fatal("decodeDNSName accepted a pointer loop")
	}
}

func TestBuildQueryRejectsRootHealthDomain(t *testing.T) {
	for _, domain := range []string{"", "."} {
		if _, _, err := buildQuery(1, domain, 1); err == nil {
			t.Fatalf("buildQuery(%q) returned nil error", domain)
		}
	}
}

func TestQTypeName(t *testing.T) {
	if got := qtypeName(65); got != "HTTPS" {
		t.Fatalf("qtypeName(65) = %q", got)
	}
	if got := qtypeName(65000); got != "TYPE65000" {
		t.Fatalf("qtypeName(65000) = %q", got)
	}
}

func TestValidateDNSResponseRejectsWrongQuestion(t *testing.T) {
	request, _, err := buildQuery(42, "example.com", 1)
	if err != nil {
		t.Fatal(err)
	}
	response, _, err := buildQuery(42, "example.net", 1)
	if err != nil {
		t.Fatal(err)
	}
	response[2] = 0x81
	response[3] = 0x80
	if _, err := validateDNSResponse(request, response); err == nil {
		t.Fatal("validateDNSResponse accepted a different question")
	}
}

func TestBuildServerFailure(t *testing.T) {
	request, _, err := buildQuery(99, "example.com", 28)
	if err != nil {
		t.Fatal(err)
	}
	response := buildServerFailure(request)
	if len(response) < dnsHeaderSize || binary.BigEndian.Uint16(response[:2]) != 99 {
		t.Fatalf("response = %x", response)
	}
	flags := binary.BigEndian.Uint16(response[2:4])
	if flags&0x8000 == 0 || flags&0x000f != 2 {
		t.Fatalf("flags = %#x, want response SERVFAIL", flags)
	}
	question, err := firstQuestion(response)
	if err != nil || question.name != "example.com" || question.type_ != 28 {
		t.Fatalf("question = %#v, %v", question, err)
	}
}

func FuzzFirstQuestion(f *testing.F) {
	seed, _, _ := buildQuery(1, "example.com", 1)
	f.Add(seed)
	f.Fuzz(func(t *testing.T, message []byte) {
		_, _ = firstQuestion(message)
	})
}
