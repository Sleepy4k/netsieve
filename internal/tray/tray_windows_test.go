//go:build windows

package tray

import (
	"encoding/binary"
	"testing"
)

func TestSupportedReturnsTrue(t *testing.T) {
	if !Supported() {
		t.Fatal("Supported() = false on Windows, want true")
	}
}

func TestMakeNIconDimensions(t *testing.T) {
	pixels := makeNIcon(16, 16)
	if len(pixels) != 256 {
		t.Fatalf("makeNIcon(16,16) = %d pixels, want 256", len(pixels))
	}
}

func TestMakeNIconColors(t *testing.T) {
	bg := pixel{0x1a, 0x1a, 0x2e, 0xff}
	fg := pixel{0xff, 0x8c, 0x00, 0xff}

	pixels := makeNIcon(16, 16)
	for i, p := range pixels {
		if p != bg && p != fg {
			t.Fatalf("pixel[%d] = %v, want either bg %v or fg %v", i, p, bg, fg)
		}
	}
}

func TestMakeNIconHasForegroundPixels(t *testing.T) {
	fg := pixel{0xff, 0x8c, 0x00, 0xff}
	pixels := makeNIcon(16, 16)
	count := 0
	for _, p := range pixels {
		if p == fg {
			count++
		}
	}
	if count == 0 {
		t.Fatal("makeNIcon produced no foreground pixels")
	}
}

func TestTrayIconNotEmpty(t *testing.T) {
	icon := trayIcon()
	if len(icon) == 0 {
		t.Fatal("trayIcon() returned empty slice")
	}
}

func TestTrayIconICOHeader(t *testing.T) {
	icon := trayIcon()
	if len(icon) < 6 {
		t.Fatalf("trayIcon() too short: %d bytes", len(icon))
	}
	reserved := binary.LittleEndian.Uint16(icon[0:2])
	iconType := binary.LittleEndian.Uint16(icon[2:4])
	count := binary.LittleEndian.Uint16(icon[4:6])
	if reserved != 0 {
		t.Fatalf("ICO reserved = %d, want 0", reserved)
	}
	if iconType != 1 {
		t.Fatalf("ICO type = %d, want 1", iconType)
	}
	if count != 1 {
		t.Fatalf("ICO count = %d, want 1", count)
	}
}

func TestTrayIconDimensions(t *testing.T) {
	icon := trayIcon()
	if len(icon) < 8 {
		t.Fatalf("trayIcon() too short: %d bytes", len(icon))
	}
	width := icon[6]
	height := icon[7]
	if width != 16 {
		t.Fatalf("ICO width = %d, want 16", width)
	}
	if height != 16 {
		t.Fatalf("ICO height = %d, want 16", height)
	}
}
