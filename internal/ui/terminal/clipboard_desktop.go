//go:build (darwin && !ios) || (linux && !android) || windows

package terminal

import (
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

const (
	clipboardVisible = 8 * time.Second
	clipboardQuiet   = 30 * time.Second
)

// Each renderer owns its requests. A program never supplies UI text.
// Only the UI thread reads the locale and touches the mounted signals.
type desktopClipboard struct {
	chinese             bool
	mu                  sync.Mutex
	view                *clipboardView
	stopped             bool
	pending             string
	expires, quietUntil time.Time
	timer               *time.Timer
}

type clipboardView struct {
	ctx    *ui.Context
	paste  *ui.Signal[string]
	shown  *ui.Signal[bool]
	posted bool
}

func (c *desktopClipboard) tr(en, zh string) string {
	if c.chinese {
		return zh
	}
	return en
}

func riskyPaste(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
}

// Bound only the preview, never the risk check or the confirmed paste.
// Make otherwise invisible controls visible, including a trailing newline.
func pastePreview(text string) (string, bool) {
	var b strings.Builder
	n := 0
	for _, r := range text {
		if n == 4000 {
			return b.String(), true
		}
		n++
		switch {
		case r == '\n':
			b.WriteString("↵\n")
		case riskyPaste(r) || unicode.Is(unicode.Cf, r):
			quoted := strconv.QuoteRuneToASCII(r)
			b.WriteString(quoted[1 : len(quoted)-1])
		default:
			b.WriteRune(r)
		}
	}
	return b.String(), false
}

func (c *desktopClipboard) onPaste(data transfer.Data) bool {
	b, err := data.Read(transfer.Text)
	if err != nil {
		return false
	}
	text := string(b)
	if strings.IndexFunc(text, riskyPaste) < 0 {
		return false
	}
	c.mu.Lock()
	v, stopped := c.view, c.stopped
	c.mu.Unlock()
	if !stopped && v != nil && v.paste.Peek() == "" {
		v.paste.Set(text)
	}
	return true
}

// Called under the emulator lock. Retain only the latest denied write,
// coalescing UI posts even for a program that copies in a loop.
func (c *desktopClipboard) blocked(text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if c.stopped || now.Before(c.quietUntil) {
		return
	}
	c.pending, c.expires = text, now.Add(clipboardVisible)
	if c.timer == nil {
		c.timer = time.AfterFunc(clipboardVisible, c.expire)
	} else {
		c.timer.Reset(clipboardVisible)
	}
	c.refreshLocked()
}

func (c *desktopClipboard) expire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !time.Now().Before(c.expires) {
		c.clearLocked()
	}
}

func (c *desktopClipboard) refreshLocked() {
	v := c.view
	if v == nil || v.posted {
		return
	}
	v.posted = true
	v.ctx.Post(func() {
		c.mu.Lock()
		v.posted = false
		active, stopped, visible := c.view == v, c.stopped, time.Now().Before(c.expires)
		c.mu.Unlock()
		if active {
			v.shown.Set(visible)
			if stopped {
				v.paste.Set("")
			}
		}
	})
}

func (c *desktopClipboard) clearLocked() {
	if c.timer != nil {
		c.timer.Stop()
		c.timer = nil
	}
	c.pending, c.expires = "", time.Time{}
	c.refreshLocked()
}

func (c *desktopClipboard) stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopped = true
	c.clearLocked()
}

func (c *desktopClipboard) dismiss(quiet bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if quiet {
		c.quietUntil = time.Now().Add(clipboardQuiet)
	}
	c.clearLocked()
}

func (c *desktopClipboard) allowOnce(v *clipboardView) {
	c.mu.Lock()
	if c.stopped || c.view != v || !time.Now().Before(c.expires) {
		c.mu.Unlock()
		return
	}
	text := c.pending
	c.clearLocked()
	c.mu.Unlock()
	v.ctx.Clipboard().SetText(text)
}

func (c *desktopClipboard) render(paste func(string)) {
	v := &clipboardView{ctx: ui.Current(), paste: ui.NewSignal("")}
	c.mu.Lock()
	v.shown = ui.NewSignal(time.Now().Before(c.expires))
	c.view = v
	c.mu.Unlock()
	ui.OnCleanup(func() {
		c.mu.Lock()
		if c.view == v {
			c.view = nil
		}
		c.mu.Unlock()
	})
	ui.DialogFor(v.paste, func(text string, panel ui.Element) {
		panel.Style(s.Width(s.Fill), s.MaxWidth(500), s.Background(theme.CSurfaceSolid), s.Radius(theme.RadiusCard))
		ui.Text(c.tr("Paste text that could run commands?", "粘贴可能执行命令的文本？")).Style(theme.FSheetTitle)
		ui.Text(c.tr("Line breaks or control characters may run commands immediately.", "文本包含换行或控制字符，粘贴后可能立即执行命令。")).Style(theme.FBody)
		preview, truncated := pastePreview(text)
		ui.ScrollView().Style(s.Width(s.Fill), s.Height(120), s.Background(theme.CTerminalBg), s.Padding(theme.S2)).Children(func() {
			ui.Text(preview).Style(theme.MonoStyle, s.TextColor(theme.CTerminalFg), s.Width(s.Fill))
		})
		if truncated {
			ui.Text(c.tr("Only the first 4,000 characters are shown. Paste sends all text.", "仅预览前 4000 个字符，粘贴将发送全部文本。")).Style(theme.FHelp)
		}
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.S2)).Children(func() {
			theme.Button(c.tr("Cancel", "取消"), theme.ButtonSecondary, func() { v.paste.Set("") })
			theme.Button(c.tr("Paste", "粘贴"), theme.ButtonDanger, func() {
				c.mu.Lock()
				active := c.view == v && !c.stopped
				c.mu.Unlock()
				if active && v.paste.Peek() == text {
					v.paste.Set("")
					paste(text)
				}
			})
		})
	})
	ui.Show(v.shown.Get, func() {
		ui.Row().Style(s.Position(s.Absolute), s.Top(theme.S2), s.Left(theme.S2), s.Right(theme.S2), s.MaxWidth(530),
			s.ZIndex(5), s.Background(theme.CSurfaceSolid), s.Radius(theme.RadiusCard), s.Padding(theme.S2),
			s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
			ui.Text(c.tr("Blocked a program from copying to the clipboard", "已阻止程序写入剪贴板")).Style(theme.FBody, s.Grow(1), s.MinWidth(0))
			theme.SmallButton(c.tr("Allow Once", "允许一次"), theme.ButtonPrimary, func() { c.allowOnce(v) })
			theme.SmallButton(c.tr("Close", "关闭"), theme.ButtonSecondary, func() { c.dismiss(true) })
		})
	})
}
