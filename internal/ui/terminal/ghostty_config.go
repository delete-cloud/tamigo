package terminal

import (
	"math"
	"strconv"
	"strings"
	"unicode"

	"github.com/delete-cloud/tamigo/internal/domain"
	s "github.com/egoist/mygo/style"
)

type terminalColorOverrides struct {
	foreground    *s.Color
	background    *s.Color
	cursor        *s.Color
	cursorText    *s.Color
	selection     *s.Color
	selectionText *s.Color
	palette       [16]s.Color
	hasPalette    [16]bool
}

func (c *terminalColorOverrides) any() bool {
	if c.foreground != nil || c.background != nil || c.cursor != nil ||
		c.cursorText != nil || c.selection != nil || c.selectionText != nil {
		return true
	}
	for _, ok := range c.hasPalette {
		if ok {
			return true
		}
	}
	return false
}

// terminalGhosttyExtra holds extended Ghostty keys layered on top of
// domain.ParseGhosttySettings' original six keys. It stays free of build-tagged
// plugin types so unit tests and both platforms share one parser.
type terminalGhosttyExtra struct {
	base domain.GhosttySettings

	fontFamily   string
	fontFeatures []string
	cellWidth    float32
	lineHeight   float32

	colors terminalColorOverrides

	pasteProtection     bool
	cursorBlink         bool
	hasCursorBlink      bool
	backgroundOpacity   float32
	paddingX, paddingY  float32
	hasPaddingX         bool
	hasPaddingY         bool
	paddingColor        string
	rightClick          string
	hasRightClick       bool
	middleClickPaste    bool
	hasMiddleClickPaste bool
	scrollMultiplier    float32
	scrollback          int
	imageLimit          int64
	hasImageLimit       bool
}

func parseTerminalGhosttyConfig(raw []byte) terminalGhosttyExtra {
	cfg := terminalGhosttyExtra{
		base:              domain.ParseGhosttySettings(raw),
		pasteProtection:   true,
		cursorBlink:       true,
		backgroundOpacity: 1,
	}
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		eq := strings.IndexByte(trimmed, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:eq])
		val := strings.TrimSpace(trimmed[eq+1:])
		switch key {
		case "font-family":
			if v := unquoteGhosttyValue(val); v != "" {
				if cfg.fontFamily != "" {
					cfg.fontFamily += ", " + v
				} else {
					cfg.fontFamily = v
				}
			}
		case "font-feature":
			for _, f := range strings.Split(val, ",") {
				if f = strings.TrimSpace(f); f != "" {
					cfg.fontFeatures = append(cfg.fontFeatures, f)
				}
			}
		case "adjust-cell-width":
			if m, ok := parseRangedGhosttyScale(val, 0.5, 2.0); ok {
				cfg.cellWidth = m
			} else {
				cfg.cellWidth = 0
			}
		case "adjust-cell-height":
			if m, ok := parseRangedGhosttyScale(val, 0.5, 2.5); ok {
				cfg.lineHeight = m
			} else {
				cfg.lineHeight = 0
			}
		case "foreground":
			if c, ok := parseTerminalHexColor(val); ok {
				cfg.colors.foreground = &c
			}
		case "background":
			if c, ok := parseTerminalHexColor(val); ok {
				cfg.colors.background = &c
			}
		case "cursor-color":
			if c, ok := parseTerminalHexColor(val); ok {
				cfg.colors.cursor = &c
			}
		case "cursor-text":
			if c, ok := parseTerminalHexColor(val); ok {
				cfg.colors.cursorText = &c
			}
		case "selection-foreground":
			if c, ok := parseTerminalHexColor(val); ok {
				cfg.colors.selectionText = &c
			}
		case "selection-background":
			if c, ok := parseTerminalHexColor(val); ok {
				cfg.colors.selection = &c
			}
		case "palette":
			for _, part := range strings.FieldsFunc(val, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
				pe := strings.IndexByte(part, '=')
				if pe <= 0 {
					continue
				}
				idx, err := strconv.Atoi(strings.TrimSpace(part[:pe]))
				if err != nil || idx < 0 || idx > 15 {
					continue
				}
				if c, ok := parseTerminalHexColor(strings.TrimSpace(part[pe+1:])); ok {
					cfg.colors.palette[idx] = c
					cfg.colors.hasPalette[idx] = true
				}
			}
		case "clipboard-paste-protection":
			if b, ok := parseGhosttyBool(val); ok {
				cfg.pasteProtection = b
			}
		case "cursor-style-blink":
			if b, ok := parseGhosttyBool(val); ok {
				cfg.cursorBlink = b
				cfg.hasCursorBlink = true
			}
		case "background-opacity":
			if f, ok := parseRangedGhosttyScale(val, 0.1, 1.0); ok {
				cfg.backgroundOpacity = f
			} else {
				cfg.backgroundOpacity = 1
			}
		case "window-padding-x":
			f, ok := parseRangedGhosttyScale(val, 0, 32)
			cfg.paddingX, cfg.hasPaddingX = f, ok
		case "window-padding-y":
			f, ok := parseRangedGhosttyScale(val, 0, 32)
			cfg.paddingY, cfg.hasPaddingY = f, ok
		case "window-padding-color":
			switch strings.ToLower(val) {
			case "background", "extend", "extend-always":
				cfg.paddingColor = strings.ToLower(val)
			}
		case "right-click-action":
			switch strings.ToLower(val) {
			case "context-menu", "paste", "copy", "copy-or-paste", "ignore":
				cfg.rightClick = strings.ToLower(val)
				cfg.hasRightClick = true
			}
		case "middle-click-paste":
			if b, ok := parseGhosttyBool(val); ok {
				cfg.middleClickPaste = b
				cfg.hasMiddleClickPaste = true
			}
		case "mouse-scroll-multiplier":
			if f, ok := parseGhosttyScale(val); ok && f > 0 {
				cfg.scrollMultiplier = f
			} else {
				cfg.scrollMultiplier = 0
			}
		case "scrollback-limit":
			if n, err := strconv.Atoi(val); err == nil && n >= 1024 {
				cfg.scrollback = n
			} else {
				cfg.scrollback = 0
			}
		case "image-storage-limit":
			if n, err := strconv.ParseInt(val, 10, 64); err == nil {
				if n < 0 {
					n = -1
				}
				cfg.imageLimit, cfg.hasImageLimit = n, true
			} else {
				cfg.imageLimit, cfg.hasImageLimit = 0, false
			}
		}
	}
	return cfg
}

func unquoteGhosttyValue(v string) string {
	if len(v) >= 2 {
		if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
			return strings.TrimSpace(v[1 : len(v)-1])
		}
	}
	return v
}

func parseGhosttyBool(v string) (bool, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

func parseNonNegativeFloat(v string) (float32, bool) {
	f, err := strconv.ParseFloat(strings.TrimSpace(v), 32)
	if err != nil || math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) || f < 0 {
		return 0, false
	}
	return float32(f), true
}

func parseGhosttyScale(v string) (float32, bool) {
	v = strings.TrimSpace(v)
	if strings.HasSuffix(v, "%") {
		f, ok := parseNonNegativeFloat(strings.TrimSpace(strings.TrimSuffix(v, "%")))
		if !ok {
			return 0, false
		}
		return f / 100, true
	}
	return parseNonNegativeFloat(v)
}

func parseRangedGhosttyScale(v string, lo, hi float32) (float32, bool) {
	f, ok := parseGhosttyScale(v)
	if !ok || f < lo || f > hi {
		return 0, false
	}
	return f, true
}

func parseTerminalHexColor(v string) (s.Color, bool) {
	v = strings.TrimSpace(v)
	if len(v) != 7 && len(v) != 9 {
		return s.Color{}, false
	}
	if v[0] != '#' {
		return s.Color{}, false
	}
	c, err := s.ParseHex(v)
	if err != nil || c.Themed() {
		return s.Color{}, false
	}
	return c, true
}
