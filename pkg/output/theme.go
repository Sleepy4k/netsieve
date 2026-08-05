package output

import (
	"os"
	"runtime"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// EnvASCII forces the plain-ASCII border set, for terminals or fonts that
// render box-drawing characters as replacement glyphs.
const EnvASCII = "NETSIEVE_ASCII"

// Theme records what the terminal can actually render. Detecting this once and
// rebuilding the styles from it keeps every view free of capability checks.
type Theme struct {
	Color   bool
	Unicode bool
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
	return theme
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
func Apply(theme Theme) {
	if !theme.Color {
		lipgloss.SetColorProfile(termenv.Ascii)
	}
	buildStyles(theme.borders())
}

func init() {
	Apply(DetectTheme(os.LookupEnv))
}
