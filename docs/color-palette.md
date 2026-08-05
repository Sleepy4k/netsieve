# NetSieve color palette

The interface uses four brand tokens plus two derived state hues. Every colour is
declared as a `lipgloss.AdaptiveColor` in
[`pkg/output/styles.go`](../pkg/output/styles.go), so Lip Gloss picks a variant
from the terminal's detected background. A fixed light foreground such as Pampas
is invisible on a light-background terminal, which is why nothing here is a plain
`lipgloss.Color`.

## Brand tokens

| Token  | Dark      | Light     | Used for |
| ------ | --------- | --------- | -------- |
| Crail  | `#C15F3C` | `#8C3F26` | Accents: logo, section titles, prompt, focused borders, errors |
| Cloudy | `#B1ADA1` | `#6F6C64` | Secondary text, labels, borders, footer help |
| Pampas | `#F4F3EE` | `#2B2A27` | Body text (inverted to ink on light terminals) |
| White  | `#FFFFFF` | `#FFFFFF` | Foreground on filled badges and the selected row |

## State hues

Success previously reused Crail, which made a success message and an error
message render identically. They are now distinguished by hue rather than by
weight alone.

| Token   | Dark      | Light     | Used for |
| ------- | --------- | --------- | -------- |
| Success | `#5F8C3F` | `#3F6127` | Connected badge, success messages |
| Warning | `#C1913C` | `#8C6526` | Warnings |
| Error   | `#C15F3C` | `#8C3F26` | Error notifications (Crail) |

## Degraded terminals

- `NO_COLOR` (any value except `0`) drops the renderer to a colourless profile,
  per [no-color.org](https://no-color.org).
- `TERM=dumb` disables both colour and box-drawing characters.
- `NETSIEVE_ASCII=1` keeps colour but swaps rounded and double borders for a
  `+ - |` set, for terminals or fonts that render box-drawing characters as
  replacement glyphs.
- A non-UTF-8 locale (`LC_ALL`, `LC_CTYPE`, or `LANG`) selects the ASCII border
  set automatically. Windows does not use these variables and is treated as
  capable unless `NETSIEVE_ASCII` says otherwise.
- `NETSIEVE_BACKGROUND=dark|light` pins the background. When it is unset,
  `COLORFGBG` is parsed; failing that, dark is assumed. The background is never
  discovered by querying the terminal: Lip Gloss answers that question with an
  OSC 11 query and waits up to five seconds for a reply, which would stall the
  first frame on a terminal that does not respond.

Detection lives in [`pkg/output/theme.go`](../pkg/output/theme.go); the shared
styles are rebuilt from the detected theme so no view needs a capability check of
its own.
