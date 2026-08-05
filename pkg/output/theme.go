package output

import (
	"os"
	"runtime"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

const (
	// EnvASCII forces the plain-ASCII border set, for terminals or fonts that
	// render box-drawing characters as replacement glyphs.
	EnvASCII = "NETSIEVE_ASCII"
	// EnvBackground pins the terminal background to "dark" or "light". Setting
	// it skips the OSC 11 query described on Background below.
	EnvBackground = "NETSIEVE_BACKGROUND"
)

// Background is how the terminal's background was determined.
type Background uint8

const (
	// BackgroundAuto means nothing in the environment identified the
	// background. Dark is assumed, which is both the common case and what
	// NetSieve's palette was originally designed against.
	BackgroundAuto Background = iota
	BackgroundDark
	BackgroundLight
)

// Theme records what the terminal can actually render. Detecting this once and
// rebuilding the styles from it keeps every view free of capability checks.
type Theme struct {
	Color      bool
	Unicode    bool
	Background Background
}

// borders is the box-drawing set a theme uses.
type borders struct {
	card     lipgloss.Border
	rule     lipgloss.Border
	emphasis lipgloss.Border
}

var unicodeBorders = borders{
	card:     lipgloss.RoundedBorder(),
	rule:     lipgloss.NormalBorder(),
	emphasis: lipgloss.DoubleBorder(),
}

// asciiBorders keeps the same shapes using characters every terminal and font
// can draw.
var asciiBorders = borders{
	card: lipgloss.Border{
		Top: "-", Bottom: "-", Left: "|", Right: "|",
		TopLeft: "+", TopRight: "+", BottomLeft: "+", BottomRight: "+",
	},
	rule: lipgloss.Border{
		Top: "-", Bottom: "-", Left: "|", Right: "|",
		TopLeft: "+", TopRight: "+", BottomLeft: "+", BottomRight: "+",
	},
	emphasis: lipgloss.Border{
		Top: "=", Bottom: "=", Left: "|", Right: "|",
		TopLeft: "+", TopRight: "+", BottomLeft: "+", BottomRight: "+",
	},
}

func (theme Theme) borders() borders {
	if theme.Unicode {
		return unicodeBorders
	}
	return asciiBorders
}

// DetectTheme inspects the environment for terminal capabilities.
//
// NO_COLOR is honoured per https://no-color.org. Unicode is assumed unless the
// locale says otherwise, because a UTF-8 terminal is the common case and
// guessing the other way would leave most users with a worse interface.
func DetectTheme(lookup func(string) (string, bool)) Theme {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	theme := Theme{Color: true, Unicode: true}

	if value, set := lookup("NO_COLOR"); set && value != "0" {
		theme.Color = false
	}
	if term, _ := lookup("TERM"); term == "dumb" {
		theme.Color, theme.Unicode = false, false
	}
	if value, set := lookup(EnvASCII); set && value != "" && value != "0" {
		theme.Unicode = false
	}
	if !utf8Locale(lookup) {
		theme.Unicode = false
	}
	theme.Background = detectBackground(lookup)
	return theme
}

// detectBackground resolves the terminal background without a round trip where
// possible.
//
// Adaptive colors otherwise make Lip Gloss send an OSC 11 query and wait up to
// five seconds for a reply. Terminals normally answer instantly, but a terminal
// that never answers would leave the interface blank for that whole timeout, so
// an explicit setting and the widely-set COLORFGBG variable are both honoured
// first.
func detectBackground(lookup func(string) (string, bool)) Background {
	if value, set := lookup(EnvBackground); set {
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "dark":
			return BackgroundDark
		case "light":
			return BackgroundLight
		}
	}
	// COLORFGBG is "foreground;background" in terminal palette indices. Index 7
	// and above is a light background; anything darker is a dark one.
	if value, set := lookup("COLORFGBG"); set {
		fields := strings.Split(value, ";")
		if background, err := strconv.Atoi(strings.TrimSpace(fields[len(fields)-1])); err == nil {
			if background >= 7 {
				return BackgroundLight
			}
			return BackgroundDark
		}
	}
	return BackgroundAuto
}

// utf8Locale reports whether the locale advertises UTF-8. Windows does not use
// these variables and its terminals handle box drawing, so it is treated as
// capable unless NETSIEVE_ASCII says otherwise.
func utf8Locale(lookup func(string) (string, bool)) bool {
	if runtime.GOOS == "windows" {
		return true
	}
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		value, set := lookup(name)
		if !set || value == "" {
			continue
		}
		normalized := strings.ToLower(strings.ReplaceAll(value, "-", ""))
		return strings.Contains(normalized, "utf8")
	}
	// No locale configured at all: assume a modern terminal rather than
	// degrading every default installation.
	return true
}

// Apply installs a theme and rebuilds the shared styles from it.
//
// Both the colour profile and the background are pinned from the environment
// rather than left to be discovered lazily. Lip Gloss and termenv answer those
// questions by writing OSC queries to the terminal and waiting up to five
// seconds each for a reply, so a terminal that never answers would leave
// NetSieve on a blank screen for ten seconds before its first frame.
func Apply(theme Theme) {
	profile := termenv.Ascii
	if theme.Color {
		// EnvColorProfile reads TERM, COLORTERM, NO_COLOR, and CLICOLOR only;
		// it never queries the terminal.
		profile = termenv.EnvColorProfile()
	}
	lipgloss.SetColorProfile(profile)
	lipgloss.SetHasDarkBackground(theme.Background != BackgroundLight)
	buildStyles(theme.borders())
}

func init() {
	Apply(DetectTheme(os.LookupEnv))
}
