package output

import (
	"runtime"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func envLookup(values map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func TestDetectTheme(t *testing.T) {
	cases := map[string]struct {
		env  map[string]string
		want Theme
	}{
		"utf-8 terminal":  {env: map[string]string{"LANG": "en_US.UTF-8"}, want: Theme{Color: true, Unicode: true}},
		"no color":        {env: map[string]string{"LANG": "en_US.UTF-8", "NO_COLOR": "1"}, want: Theme{Color: false, Unicode: true}},
		"no color zero":   {env: map[string]string{"LANG": "en_US.UTF-8", "NO_COLOR": "0"}, want: Theme{Color: true, Unicode: true}},
		"dumb terminal":   {env: map[string]string{"TERM": "dumb"}, want: Theme{Color: false, Unicode: false}},
		"forced ascii":    {env: map[string]string{"LANG": "en_US.UTF-8", EnvASCII: "1"}, want: Theme{Color: true, Unicode: false}},
		"no locale":       {env: map[string]string{}, want: Theme{Color: true, Unicode: true}},
		"lc_all wins":     {env: map[string]string{"LC_ALL": "C", "LANG": "en_US.UTF-8"}, want: Theme{Color: true, Unicode: false}},
		"utf8 no hyphens": {env: map[string]string{"LANG": "en_US.utf8"}, want: Theme{Color: true, Unicode: true}},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			got := DetectTheme(envLookup(test.env))
			want := test.want
			// Windows does not use locale variables, so a non-UTF-8 locale is
			// not a reason to degrade there.
			if runtime.GOOS == "windows" && (name == "lc_all wins") {
				want.Unicode = true
			}
			if got != want {
				t.Fatalf("DetectTheme(%v) = %+v, want %+v", test.env, got, want)
			}
		})
	}
}

// The ASCII theme must draw the same shapes without box-drawing characters, so
// a terminal or font that cannot render them still gets a readable frame.
func TestASCIIThemeAvoidsBoxDrawingCharacters(t *testing.T) {
	t.Cleanup(func() { Apply(Theme{Color: true, Unicode: true}) })

	Apply(Theme{Color: true, Unicode: false})
	rendered := HeaderCard(40).Render("content") + "\n" +
		Modal(40).Render("modal") + "\n" +
		LogHeader(40).Render("heading")
	for _, char := range rendered {
		if char > 0x7f {
			t.Fatalf("ASCII theme rendered a non-ASCII character %q:\n%s", char, rendered)
		}
	}

	Apply(Theme{Color: true, Unicode: true})
	if !strings.ContainsAny(HeaderCard(40).Render("content"), "─│╭╮╰╯") {
		t.Fatal("Unicode theme did not restore box-drawing borders")
	}
}

// Every view sizes itself from these helpers, so they must stay well defined at
// the extremes rather than producing negative widths.
func TestLayoutHelpersSurviveExtremeWidths(t *testing.T) {
	for _, width := range []int{-10, 0, 1, 2, 40, 62, 86, 124, 150, 400} {
		columns := ResponsiveGridColumns(width, 20, 4)
		if len(columns) == 0 {
			t.Fatalf("width %d produced no columns", width)
		}
		total := GridColumnGap * (len(columns) - 1)
		for _, column := range columns {
			if column < 0 {
				t.Fatalf("width %d produced a negative column: %v", width, columns)
			}
			total += column
		}
		if width > 0 && total != width {
			t.Fatalf("width %d: columns total %d, want the full width used: %v", width, total, columns)
		}
		if got := ContentWidth(HeaderCardStyle, width); got < 0 {
			t.Fatalf("width %d: ContentWidth = %d", width, got)
		}
		if got := lipgloss.Width(HeaderCard(width).Render("x")); width > 2 && got != width {
			t.Fatalf("width %d: rendered card width = %d", width, got)
		}
	}
}

// The header stacks on narrow terminals and sits beside the logo on wide ones.
func TestHeaderColumnsStackOnlyWhenTooNarrow(t *testing.T) {
	logo := "LOGO"
	if _, _, stacked := HeaderColumns(WidthStackedHeader-1, logo); !stacked {
		t.Fatal("header did not stack below the stacking breakpoint")
	}
	logoWidth, infoWidth, stacked := HeaderColumns(WidthStackedHeader, logo)
	if stacked {
		t.Fatal("header stacked at the breakpoint")
	}
	if logoWidth != lipgloss.Width(logo) {
		t.Fatalf("logo width = %d, want it sized from its content", logoWidth)
	}
	if logoWidth+infoWidth+GridColumnGap != WidthStackedHeader {
		t.Fatalf("columns %d + %d do not fill %d", logoWidth, infoWidth, WidthStackedHeader)
	}
}
