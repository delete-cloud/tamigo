package files

import (
	"path"
	"strings"

	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// MyGo has built-in grammars for the other languages in the mobile editor.
var perlLanguage = func() *editor.Language {
	words := map[string]editor.TokenKind{}
	for _, word := range strings.Fields("my our local sub use no require package if elsif else unless while until for foreach do last next redo return print say die warn eval") {
		words[word] = editor.TokenKeyword
	}
	lexer, err := editor.NewLexer(editor.LexerRules{
		LineComments: []string{"#"}, Variables: true, Calls: true, Words: words,
		Strings: []editor.StringRule{
			{Open: "'", Close: "'", Escape: '\\'},
			{Open: "\"", Close: "\"", Escape: '\\', Variables: true},
		},
	})
	if err != nil {
		panic(err)
	}
	return &editor.Language{Name: "Perl", LineComment: "#", Tokenizer: lexer}
}()

func editorLanguage(name string) *editor.Language {
	if name == "Perl" {
		return perlLanguage
	}
	return editor.LanguageNamed(name)
}

func detectEditorLanguage(file, text string) string {
	base := path.Base(file)
	switch base {
	case ".bash_logout", ".zprofile", ".zshenv":
		return "Shell"
	case "Pipfile":
		return "TOML"
	}
	switch strings.ToLower(path.Ext(base)) {
	case ".env":
		return "Shell"
	case ".pl", ".pm":
		return "Perl"
	case ".xml", ".svg", ".plist":
		return "HTML"
	case ".kt":
		return "Java"
	case ".conf":
		base = "" // Unknown configuration format, not necessarily TOML.
	}
	if lang := editor.LanguageForText(base, text); lang != nil {
		return lang.Name
	}
	if line, _, _ := strings.Cut(text, "\n"); strings.HasPrefix(line, "#!") && strings.Contains(line, "perl") {
		return "Perl"
	}
	return ""
}

func renderEditorSheet(c *Controller) {
	e := c.Editor
	// DialogBase writes false on Escape, Android back or outside clicks.
	// Keep that request separate from the controller's document lifetime.
	visible := ui.NewSignal(e.Open.Peek())
	ui.Watch(e.Open.Get, func(open, _ bool) { visible.Set(open) })
	ui.Watch(visible.Get, func(show, _ bool) {
		if !show && e.Open.Peek() {
			c.CloseEditor()
			visible.Set(e.Open.Peek())
		}
	})
	ui.DialogBase(visible, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(theme.CScrim), theme.SafeAreaPadding(theme.S2))
		panel.Style(s.Width(s.Fill), s.MaxWidth(760), s.MaxHeight(s.Fill))
		theme.Sheet(trPeek(c.app, i18n.KeyFilesRemoteEditorTitle), "", func() {
			ui.Column().Style(s.Width(s.Fill), s.MinHeight(0), s.Gap(theme.S2)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
					ui.Text(e.FilePath.Get).Style(theme.FCode, s.SingleLine(true), s.MinWidth(0), s.Grow(1))
					ui.Show(e.IsDirty, func() {
						theme.Tag(func() string { return tr(c.app, i18n.KeyFilesEditorModified) }, theme.IconPencil, theme.TagWarning)
					})
				})
				ui.Show(func() bool { return e.Error.Get() != "" }, func() {
					ui.Text(e.Error.Get).Style(theme.FHelp, s.TextColor(theme.CDanger))
				})
				ui.Show(e.Loading.Get, func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
						ui.Spinner()
						ui.Text(func() string { return tr(c.app, i18n.KeyFilesEditorLoading) })
					})
				})
				ui.Show(e.Loaded.Get, func() { renderEditorBuffer(c) })
			})
		}, func() {
			theme.Button(func() string { return tr(c.app, i18n.KeyFilesEditorClose) }, theme.ButtonGhost, c.CloseEditor).Disabled(e.Saving.Get)
			ui.Show(e.Loaded.Get, func() {
				theme.Button(func() string { return tr(c.app, i18n.KeyCommonRevert) }, theme.ButtonSecondary, c.RevertEditor).
					Disabled(func() bool { return !e.IsDirty() || e.Saving.Get() })
				theme.ButtonWith(func() string {
					if e.Saving.Get() {
						return tr(c.app, i18n.KeyFilesEditorSaving)
					}
					return tr(c.app, i18n.KeyFilesEditorSaveFile)
				}, theme.IconCheck, theme.ButtonPrimary, theme.ButtonRegular, c.SaveEditor).
					Disabled(func() bool { return !e.IsDirty() || !e.connectedUI() || e.Saving.Get() })
			}, func() {
				ui.Show(func() bool { return !e.Loading.Get() }, func() {
					theme.Button(c.editorLabel("Try Again", "重试"), theme.ButtonSecondary, func() {
						if t := e.target; t.connected() {
							c.OpenRemoteEditor(t.pane, t.file)
						}
					}).Disabled(func() bool { return !e.connectedUI() })
				})
			})
		})
		renderEditorConfirmation(c)
	})
}

func (e *EditorState) connectedUI() bool {
	t := e.target
	return t != nil && t.pane.Kind.Get() == PaneRemote && t.pane.MachineID.Get() == t.machine &&
		t.pane.SessionID.Get() == t.session
}

func renderEditorConfirmation(c *Controller) {
	e := c.Editor
	ui.DialogBase(e.ConfirmClose, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(theme.CScrim), theme.SafeAreaPadding(theme.S2))
		panel.Style(s.Width(s.Fill), s.MaxWidth(480))
		theme.Sheet(c.editorLabel("Save changes?", "保存修改？"), path.Base(e.FilePath.Peek()), func() {
			ui.Text(c.editorLabel("Unsaved changes will be lost.", "未保存的修改将会丢失。")).Style(theme.FHelp)
		}, func() {
			theme.Button(trPeek(c.app, i18n.KeyCommonCancel), theme.ButtonGhost, func() { e.ConfirmClose.Set(false) })
			theme.Button(c.editorLabel("Discard", "放弃修改"), theme.ButtonDanger, func() {
				if e.ConfirmClose.Peek() && !e.Saving.Peek() {
					c.finishEditor(e.pending)
				}
			})
			theme.Button(trPeek(c.app, i18n.KeyCommonSave), theme.ButtonPrimary, c.SaveEditor).
				Disabled(func() bool { return !e.connectedUI() || e.Saving.Get() })
		})
	})
	ui.Watch(e.ConfirmClose.Get, func(confirm, _ bool) {
		if !confirm {
			e.pending = nil
		}
	})
}

func renderEditorBuffer(c *Controller) {
	e := c.Editor
	content := e.Content.Peek()
	buf := editor.NewBuffer(content)
	st := &editor.State{Buffer: buf, Indent: editor.IndentDetect,
		Label:       c.editorLabel("Remote file contents", "远程文件内容"),
		Placeholder: trPeek(c.app, i18n.KeyFilesEditorPlaceholder)}
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
		ui.DynamicOn(func() i18n.Locale { return currentLocale(c.app) }, func(loc i18n.Locale) {
			opts := []theme.Option[string]{{Label: c.editorLabel("Plain Text", "纯文本")}}
			for _, lang := range editor.Languages() {
				opts = append(opts, theme.Option[string]{Value: lang.Name, Label: lang.Name})
			}
			opts = append(opts, theme.Option[string]{Value: "Perl", Label: "Perl"})
			theme.Picker(e.Language, opts).Label(c.editorLabel("Language", "语言"))
			ui.Checkbox(e.Wrap, c.editorLabel("Wrap lines", "自动换行"))
		})
	})
	ui.Show(func() bool { return !e.connectedUI() }, func() {
		ui.Text(c.editorError(errEditorDisconnected)).Style(theme.FHelp, s.TextColor(theme.CDanger))
	})
	editor.View(st).Style(s.Width(s.Fill), s.Height(400), s.MinHeight(0), s.Shrink(1), s.When(theme.Compact, s.Height(640)))
	ui.Watch(e.Language.Get, func(name, _ string) {
		buf.SetLanguage(editorLanguage(name))
		st.Refresh()
	})
	ui.Watch(e.Wrap.Get, func(wrap, _ bool) {
		st.SoftWrap = wrap
		st.Refresh()
	})
	// WriteTo keeps each line's original ending, even for mixed CRLF/LF.
	// Ignore our own updates so typing preserves the undo stack.
	ui.Watch(st.Version, func(version, prev uint64) {
		if version != prev {
			var b strings.Builder
			_, _ = buf.WriteTo(&b)
			content = b.String()
			e.Content.Set(content)
		}
	})
	ui.Watch(e.Content.Get, func(text, _ string) {
		if text != content {
			content = text
			buf.Reset(text)
			st.Refresh()
		}
	})
}
