package theme

import (
	"embed"
	"fmt"
	"path"
	"strings"
	"sync"
	"unicode"

	mygo "github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

//go:embed icons/lucide/*.svg
var lucideFS embed.FS

//go:embed icons/os/*.svg
var osLogoFS embed.FS

// IconName identifies a vendored Lucide SVG icon (ISC license, see icons/lucide/LICENSE).
type IconName string

// Curated icon names matching Tamio's RXIcon Lucide catalog plus OpenDAL/UI icons.
const (
	IconActivity         IconName = "activity"
	IconAppWindow        IconName = "app-window"
	IconArrowDown        IconName = "arrow-down"
	IconArrowLeft        IconName = "arrow-left"
	IconArrowLeftRight   IconName = "arrow-left-right"
	IconArrowRight       IconName = "arrow-right"
	IconArrowUp          IconName = "arrow-up"
	IconArrowUpDown      IconName = "arrow-up-down"
	IconAudioWaveform    IconName = "audio-waveform"
	IconBell             IconName = "bell"
	IconBot              IconName = "bot"
	IconBox              IconName = "box"
	IconCheck            IconName = "check"
	IconChevronDown      IconName = "chevron-down"
	IconChevronLeft      IconName = "chevron-left"
	IconChevronRight     IconName = "chevron-right"
	IconChevronUp        IconName = "chevron-up"
	IconChevronsUpDown   IconName = "chevrons-up-down"
	IconCircle           IconName = "circle"
	IconCircleArrowDown  IconName = "circle-arrow-down"
	IconCircleArrowUp    IconName = "circle-arrow-up"
	IconCircleCheck      IconName = "circle-check"
	IconCircleDot        IconName = "circle-dot"
	IconCircleEllipsis   IconName = "circle-ellipsis"
	IconCircleHelp       IconName = "circle-help"
	IconCircleMinus      IconName = "circle-minus"
	IconCircleStop       IconName = "circle-stop"
	IconCircleX          IconName = "circle-x"
	IconClipboardCopy    IconName = "clipboard-copy"
	IconClock            IconName = "clock"
	IconCloud            IconName = "cloud"
	IconCloudDownload    IconName = "cloud-download"
	IconCloudUpload      IconName = "cloud-upload"
	IconCodeXML          IconName = "code-xml"
	IconContainer        IconName = "container"
	IconCopy             IconName = "copy"
	IconCopyPlus         IconName = "copy-plus"
	IconCPU              IconName = "cpu"
	IconDatabase         IconName = "database"
	IconDownload         IconName = "download"
	IconEllipsis         IconName = "ellipsis"
	IconExternalLink     IconName = "external-link"
	IconEye              IconName = "eye"
	IconEyeOff           IconName = "eye-off"
	IconFile             IconName = "file"
	IconFileArchive      IconName = "file-archive"
	IconFilePlus         IconName = "file-plus"
	IconFileText         IconName = "file-text"
	IconFilm             IconName = "film"
	IconFingerprint      IconName = "fingerprint"
	IconFolder           IconName = "folder"
	IconFolderOpen       IconName = "folder-open"
	IconFolderPlus       IconName = "folder-plus"
	IconForward          IconName = "forward"
	IconGauge            IconName = "gauge"
	IconGlobe            IconName = "globe"
	IconGripVertical     IconName = "grip-vertical"
	IconHardDrive        IconName = "hard-drive"
	IconHistory          IconName = "history"
	IconHouse            IconName = "house"
	IconImage            IconName = "image"
	IconImport           IconName = "import"
	IconInfo             IconName = "info"
	IconKeyboard         IconName = "keyboard"
	IconKeyRound         IconName = "key-round"
	IconKeySquare        IconName = "key-square"
	IconLaptop           IconName = "laptop"
	IconLayers           IconName = "layers"
	IconLink             IconName = "link"
	IconList             IconName = "list"
	IconListFilter       IconName = "list-filter"
	IconLock             IconName = "lock"
	IconLogOut           IconName = "log-out"
	IconMemoryStick      IconName = "memory-stick"
	IconMessageSquare    IconName = "message-square-text"
	IconMonitor          IconName = "monitor"
	IconMousePointer     IconName = "mouse-pointer-click"
	IconNetwork          IconName = "network"
	IconPackage          IconName = "package"
	IconPalette          IconName = "palette"
	IconPanelLeft        IconName = "panel-left"
	IconPanelRight       IconName = "panel-right"
	IconPanelTop         IconName = "panel-top"
	IconPencil           IconName = "pencil"
	IconPlay             IconName = "play"
	IconPlug             IconName = "plug"
	IconPlus             IconName = "plus"
	IconRedo             IconName = "redo-2"
	IconRefreshCW        IconName = "refresh-cw"
	IconRotateCCW        IconName = "rotate-ccw"
	IconRotateCW         IconName = "rotate-cw"
	IconSearch           IconName = "search"
	IconServer           IconName = "server"
	IconSettings         IconName = "settings"
	IconShare            IconName = "share-2"
	IconShield           IconName = "shield"
	IconShieldCheck      IconName = "shield-check"
	IconSlidersHoriz     IconName = "sliders-horizontal"
	IconSlidersVert      IconName = "sliders-vertical"
	IconSmartphone       IconName = "smartphone"
	IconSparkles         IconName = "sparkles"
	IconSquare           IconName = "square"
	IconSquareArrowOut   IconName = "square-arrow-out-up-right"
	IconSquareCheck      IconName = "square-check"
	IconSquarePlus       IconName = "square-plus"
	IconSquareTerminal   IconName = "square-terminal"
	IconTerminal         IconName = "terminal"
	IconTextCursor       IconName = "text-cursor"
	IconTextLarger       IconName = "a-arrow-up"
	IconTextSmaller      IconName = "a-arrow-down"
	IconTrash            IconName = "trash-2"
	IconTriangleAlert    IconName = "triangle-alert"
	IconType             IconName = "type"
	IconUndo             IconName = "undo-2"
	IconUpload           IconName = "upload"
	IconUser             IconName = "user"
	IconWifi             IconName = "wifi"
	IconX                IconName = "x"
	IconZap              IconName = "zap"
)

var (
	parsedLucide = map[IconName]*ui.SVG{}
	parsedOSLogo = map[string]*ui.SVG{}
	menuIcons    sync.Map // IconName -> *mygo.MenuIcon
)

func init() {
	entries, err := lucideFS.ReadDir("icons/lucide")
	if err != nil {
		panic(fmt.Sprintf("theme: read embedded lucide icons: %v", err))
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".svg") {
			continue
		}
		data, err := lucideFS.ReadFile(path.Join("icons/lucide", entry.Name()))
		if err != nil {
			panic(fmt.Sprintf("theme: read lucide %s: %v", entry.Name(), err))
		}
		name := IconName(strings.TrimSuffix(entry.Name(), ".svg"))
		parsedLucide[name] = ui.MustParseSVG(data)
	}

	osEntries, err := osLogoFS.ReadDir("icons/os")
	if err != nil {
		panic(fmt.Sprintf("theme: read embedded os logos: %v", err))
	}
	for _, entry := range osEntries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".svg") {
			continue
		}
		data, err := osLogoFS.ReadFile(path.Join("icons/os", entry.Name()))
		if err != nil {
			panic(fmt.Sprintf("theme: read os logo %s: %v", entry.Name(), err))
		}
		name := strings.TrimSuffix(entry.Name(), ".svg")
		parsedOSLogo[name] = ui.MustParseSVG(data)
	}
}

// IconSVG returns the parsed *ui.SVG for a vendored Lucide icon name.
// Panics on unknown icon names so typos fail fast in development and tests.
func IconSVG(name IconName) *ui.SVG {
	svg, ok := parsedLucide[name]
	if !ok {
		panic(fmt.Sprintf("theme: unknown icon %q", name))
	}
	return svg
}

// HasIcon reports whether a Lucide icon name is vendored.
func HasIcon(name IconName) bool {
	_, ok := parsedLucide[name]
	return ok
}

// MenuIcon returns a cached template ui.MenuIcon for a vendored Lucide icon,
// suitable for native NSMenu items and Picker options.
func MenuIcon(name IconName) ui.MenuIcon {
	if name == "" {
		return nil
	}
	if cached, ok := menuIcons.Load(name); ok {
		return cached.(ui.MenuIcon)
	}
	mi, err := mygo.NewMenuIconSVG(IconSVG(name), true)
	if err != nil {
		panic(fmt.Sprintf("theme: menu icon %q: %v", name, err))
	}
	actual, _ := menuIcons.LoadOrStore(name, mi)
	return actual.(ui.MenuIcon)
}

// Icon renders a monochrome Lucide SVG icon tinted to color at size×size DIPs.
func Icon(name IconName, size float32, color s.Color) ui.Element {
	if size <= 0 {
		size = 14
	}
	attrs := []s.Attr{
		s.Width(size),
		s.Height(size),
		s.Shrink(0),
	}
	if color != (s.Color{}) {
		attrs = append(attrs, s.TextColor(color))
	}
	return ui.Icon(IconSVG(name)).Style(attrs...)
}

// OSLogoAsset maps a release string (e.g. "Ubuntu 24.04 LTS", "Debian GNU/Linux 12")
// to one of Tamio's 12 OS logo assets, or "" when release is empty.
func OSLogoAsset(release string) string {
	lower := strings.ToLower(strings.TrimSpace(release))
	if lower == "" {
		return ""
	}
	marks := []struct {
		match string
		asset string
	}{
		{"macos", "os-apple"},
		{"mac os", "os-apple"},
		{"darwin", "os-apple"},
		{"ubuntu", "os-ubuntu"},
		{"debian", "os-debian"},
		{"fedora", "os-fedora"},
		{"arch", "os-archlinux"},
		{"alpine", "os-alpinelinux"},
		{"nixos", "os-nixos"},
		{"rocky", "os-rockylinux"},
		{"centos", "os-centos"},
		{"freebsd", "os-freebsd"},
		{"windows", "os-windows"},
	}
	for _, m := range marks {
		if strings.Contains(lower, m.match) {
			return m.asset
		}
	}
	return "os-linux"
}

// OSLogoSVG returns the parsed template SVG for a release string, or nil if release is empty.
func OSLogoSVG(release string) *ui.SVG {
	asset := OSLogoAsset(release)
	if asset == "" {
		return nil
	}
	return parsedOSLogo[asset]
}

// OSLogo renders the monochrome OS distribution mark tinted inkSecondary at size×size DIPs.
// Returns an empty zero-size box when release is empty.
func OSLogo(release string, size float32) ui.Element {
	if size <= 0 {
		size = 13
	}
	svg := OSLogoSVG(release)
	if svg == nil {
		return ui.Box().Style(s.Size(0, 0))
	}
	return ui.Icon(svg).Style(
		s.Width(size),
		s.Height(size),
		s.Shrink(0),
		s.TextColor(s.Palette.TextMuted),
	).Tooltip(release)
}

// Flag extracts a country flag emoji from a Tamio-style server name
// (e.g. "JP Tokyo", "us-sjc-1", "SG-EDGE-1"), returning "" if none matches.
func Flag(machineName string) string {
	trimmed := strings.TrimSpace(machineName)
	if trimmed == "" {
		return ""
	}
	tokens := strings.FieldsFunc(trimmed, func(r rune) bool {
		return !unicode.IsLetter(r)
	})
	if len(tokens) == 0 {
		return ""
	}
	limit := min(2, len(tokens))
	for _, tok := range tokens[:limit] {
		code := strings.ToUpper(tok)
		if code == "UK" {
			code = "GB"
		}
		if flag, ok := countryFlags[code]; ok {
			return flag
		}
	}
	return ""
}

var countryFlags = map[string]string{
	"AU": "🇦🇺",
	"BR": "🇧🇷",
	"CA": "🇨🇦",
	"CH": "🇨🇭",
	"CN": "🇨🇳",
	"DE": "🇩🇪",
	"ES": "🇪🇸",
	"FI": "🇫🇮",
	"FR": "🇫🇷",
	"GB": "🇬🇧",
	"HK": "🇭🇰",
	"ID": "🇮🇩",
	"IE": "🇮🇪",
	"IN": "🇮🇳",
	"IT": "🇮🇹",
	"JP": "🇯🇵",
	"KR": "🇰🇷",
	"MY": "🇲🇾",
	"NL": "🇳🇱",
	"NO": "🇳🇴",
	"NZ": "🇳🇿",
	"PL": "🇵🇱",
	"SE": "🇸🇪",
	"SG": "🇸🇬",
	"TW": "🇹🇼",
	"US": "🇺🇸",
	"VN": "🇻🇳",
}
