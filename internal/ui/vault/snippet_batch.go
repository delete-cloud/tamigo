package vault

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// Page builders receive only AppState. Match them to the owning shell by
// window as well, so two windows do not share a dialog or its refresh timer.
// Like ui.Current, this registry is accessed only on the UI thread.
type snippetWindow struct {
	window *ui.Context
	app    *state.AppState
}

var snippetWindows = make(map[snippetWindow]*snippetBatchSheet)

// BindSnippetWindow owns the batch outside responsive and route-specific
// views. Disposing the shell cancels even a batch whose page is unmounted.
func BindSnippetWindow(app *state.AppState) {
	key := snippetWindow{ui.Current(), app}
	sheet := newSnippetBatchSheet()
	snippetWindows[key] = sheet
	ui.OnCleanup(func() {
		delete(snippetWindows, key)
		sheet.closeBatch()
	})
}

type snippetBatch struct {
	cancel            context.CancelFunc
	stopTimer         func()
	rows              []*ui.Signal[state.SnippetProgress]
	running, stopping *ui.Signal[bool]
}

func (c *snippetsController) batchText(en, zh string) string {
	if c.app.Locale.Peek() == i18n.LocaleZHCN {
		return zh
	}
	return en
}

func (c *snippetBatchSheet) resetBatch() {
	if run := c.batchRun.Peek(); run != nil {
		run.cancel()
		if run.stopTimer != nil {
			run.stopTimer()
		}
		c.batchRun.Set(nil)
	}
	c.confirmClose.Set(false)
}

func (c *snippetBatchSheet) closeBatch() {
	c.resetBatch()
	c.batchOpen.Set(false)
}

func (c *snippetsController) executeBatch() {
	if !c.batchOpen.Peek() || c.batchRun.Peek() != nil {
		return
	}
	var selected []domain.Machine
	for _, t := range c.batchTargets.Peek() {
		if t.Selected.Peek() {
			if !matchesBatchTarget(t.Machine, c.batchQuery.Peek()) {
				return
			}
			selected = append(selected, t.Machine)
		}
	}
	if len(selected) == 0 {
		c.batchErr.Set(c.batchText("Select at least one server", "请至少选择一台服务器"))
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	jobs, err := c.app.StartSnippetBatch(ctx, c.batchSnippetID.Peek(), c.batchCode.Peek(), selected)
	if err != nil {
		cancel()
		c.batchErr.Set(c.batchText("Snippet or servers changed. Reopen Batch Run to review.", "脚本或服务器已更改，请重新打开批量执行并核对。"))
		return
	}
	c.batchErr.Set("")
	c.trackJobs(jobs, cancel)
}

// The timer holds the window-owned sheet, never a disposed page controller.
func (c *snippetBatchSheet) trackJobs(jobs []*state.SnippetJob, cancel context.CancelFunc) {
	run := &snippetBatch{cancel: cancel, running: ui.NewSignal(true), stopping: ui.NewSignal(false)}
	for _, job := range jobs {
		run.rows = append(run.rows, ui.NewSignal(job.Snapshot()))
	}
	c.batchRun.Set(run)

	// Only this run can publish its snapshots. No SSH worker retains UI state.
	window := ui.Current()
	var refresh func()
	refresh = func() {
		if c.batchRun.Peek() != run {
			return
		}
		done := true
		for i, job := range jobs {
			if run.rows[i].Peek().Done {
				continue
			}
			p := job.Snapshot()
			run.rows[i].Set(p)
			done = done && p.Done
		}
		if done {
			run.running.Set(false)
			c.confirmClose.Set(false)
			run.stopTimer = nil
			cancel()
			return
		}
		run.stopTimer = window.After(150*time.Millisecond, refresh)
	}
	refresh()
}

func matchesBatchTarget(m domain.Machine, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	return q == "" || strings.Contains(strings.ToLower(m.Name), q) ||
		strings.Contains(strings.ToLower(m.RemoteAddress), q)
}

func (c *snippetsController) batchPicker() {
	tr := c.batchText
	visible := ui.NewMemoFunc(func() []batchTarget {
		q := c.batchQuery.Get()
		var targets []batchTarget
		for _, target := range c.batchTargets.Get() {
			if matchesBatchTarget(target.Machine, q) {
				targets = append(targets, target)
			}
		}
		return targets
	}, nil)
	theme.Box(func() {
		theme.CapsLabel(tr("Target Hosts", "目标服务器"), s.Color{})
		ui.Show(func() bool { return len(c.batchTargets.Get()) == 0 }, func() {
			theme.HelpText(tr("Add a server first.", "请先添加服务器。"), false)
		}, func() {
			search := tr("Search name or address", "搜索名称或地址")
			theme.TextField(c.batchQuery, search, false).Label(search)
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.S2), s.Wrap(true)).Children(func() {
				theme.SmallButton(func() string {
					if strings.TrimSpace(c.batchQuery.Get()) != "" {
						return tr("Select Matches", "全选匹配项")
					}
					return tr("Select All", "全选")
				}, theme.ButtonGhost, func() {
					for _, t := range visible.Peek() {
						t.Selected.Set(true)
					}
				}).Disabled(func() bool { return len(visible.Get()) == 0 })
				theme.SmallButton(tr("Clear All", "清空选择"), theme.ButtonGhost, func() {
					for _, t := range c.batchTargets.Peek() {
						t.Selected.Set(false)
					}
				})
				ui.Show(func() bool { return c.batchQuery.Get() != "" }, func() {
					theme.SmallButton(tr("Show All", "显示全部"), theme.ButtonGhost, func() { c.batchQuery.Set("") })
				})
			})
			ui.Show(func() bool { return len(visible.Get()) == 0 }, func() {
				theme.HelpText(tr("No matches", "无匹配项"), false)
			})
			ui.For(visible, func(t batchTarget) uuid.UUID { return t.Machine.ID }, func(t batchTarget) {
				m := t.Machine
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.S1)).Children(func() {
					ui.Checkbox(t.Selected, m.Name)
					ui.Text(net.JoinHostPort(m.RemoteAddress, m.RemotePort)).Style(theme.FCode, s.TextColor(s.Palette.TextMuted))
				})
			})
		})
	})
}

func (c *snippetsController) batchResult(row *ui.Signal[state.SnippetProgress]) {
	tr := c.batchText
	theme.Box(func() {
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
			ui.Text(row.Peek().MachineName).Style(theme.FBodyStrong)
			ui.Text(row.Peek().Address).Style(theme.FHelp)
			ui.Text(func() string { return formatDurationShort(row.Get().Duration) }).Style(theme.FHelp, theme.FTabular)
			ui.DynamicOn(func() string {
				p := row.Get()
				switch {
				case p.Canceled:
					return tr("Canceled", "已取消")
				case p.Running:
					return tr("Running…", "执行中…")
				case !p.Done:
					return tr("Waiting", "等待中")
				case p.Err != "":
					return tr("Error", "错误")
				default:
					return fmt.Sprintf(tr("Exit %d", "退出码 %d"), p.ExitCode)
				}
			}, func(label string) {
				p := row.Peek()
				switch {
				case !p.Done || p.Canceled:
					theme.Tag(label, "", theme.TagNeutral)
				case p.Err != "" || p.ExitCode != 0:
					theme.Tag(label, theme.IconX, theme.TagDanger)
				default:
					theme.Tag(label, theme.IconCheck, theme.TagSuccess)
				}
			})
		})
		ui.Show(func() bool { return row.Get().Err != "" }, func() {
			ui.Text(row.Peek().Err).Style(theme.FHelp, s.TextColor(theme.CDanger))
		})
		ui.Show(func() bool { return row.Get().Truncated }, func() {
			theme.HelpText(tr("Showing the last 32 KiB per stream.", "每个输出流仅保留最后 32 KiB。"), false)
		})
		ui.Show(func() bool { return row.Get().Stdout != "" }, func() {
			ui.Box().Style(s.Width(s.Fill), s.Padding(theme.S2), s.Radius(theme.RadiusMD), s.Background(theme.CTerminalBg)).Children(func() {
				ui.Text(func() string { return strings.TrimRight(row.Get().Stdout, "\r\n") }).Style(theme.FCode, s.TextColor(theme.CTerminalFg))
			})
		})
		ui.Show(func() bool { return row.Get().Stderr != "" }, func() {
			ui.Text(func() string { return tr("stderr: ", "标准错误：") + strings.TrimRight(row.Get().Stderr, "\r\n") }).Style(theme.FCode, s.TextColor(theme.CWarning))
		})
	})
}

func (c *snippetsController) batchFooter() {
	tr := c.batchText
	ui.DynamicOn(c.batchRun.Get, func(run *snippetBatch) {
		if run == nil {
			type selection struct{ total, hidden int }
			selected := ui.NewMemo(func() selection {
				q := c.batchQuery.Get()
				var count selection
				for _, t := range c.batchTargets.Get() {
					if t.Selected.Get() {
						count.total++
						if !matchesBatchTarget(t.Machine, q) {
							count.hidden++
						}
					}
				}
				return count
			})
			ui.Text(func() string {
				count := selected.Get()
				if count.hidden > 0 {
					return fmt.Sprintf(tr("%d selected (%d hidden). Show all to run.", "已选 %d 台（隐藏 %d 台），请显示全部后执行。"), count.total, count.hidden)
				}
				return fmt.Sprintf(tr("%d selected", "已选 %d 台"), count.total)
			}).Style(theme.FHelp, theme.FTabular)
			theme.Button(tr("Close", "关闭"), theme.ButtonSecondary, c.closeBatch)
			theme.Button(tr("Execute Batch", "批量执行"), theme.ButtonPrimary, c.executeBatch).Disabled(func() bool {
				count := selected.Get()
				return count.total == 0 || count.hidden != 0
			})
			return
		}
		ui.Show(c.confirmClose, func() {
			ui.Text(tr("Stop and close? Remote processes may continue.", "停止并关闭？远程进程可能继续运行。")).Style(theme.FHelp, s.TextColor(theme.CWarning))
			theme.Button(tr("Keep Open", "保持打开"), theme.ButtonSecondary, func() { c.confirmClose.Set(false) })
			theme.Button(tr("Stop and Close", "停止并关闭"), theme.ButtonDanger, c.closeBatch)
		}, func() {
			ui.Text(func() string {
				finished, success := 0, 0
				for _, row := range run.rows {
					p := row.Get()
					if p.Done {
						finished++
						if !p.Canceled && p.Err == "" && p.ExitCode == 0 {
							success++
						}
					}
				}
				if run.running.Get() {
					return fmt.Sprintf(tr("%d of %d finished", "已完成 %d / %d"), finished, len(run.rows))
				}
				return fmt.Sprintf(tr("%d of %d succeeded", "成功 %d / %d"), success, len(run.rows))
			}).Style(theme.FHelp, theme.FTabular)
			ui.Show(run.stopping, func() {
				theme.HelpText(tr("Remote processes may continue.", "远程进程可能继续运行。"), false)
			})
			theme.Button(tr("Close", "关闭"), theme.ButtonSecondary, func() {
				if run.running.Peek() {
					c.confirmClose.Set(true)
				} else {
					c.closeBatch()
				}
			})
			ui.Show(run.running, func() {
				theme.Button(tr("Stop", "停止"), theme.ButtonDanger, func() {
					run.stopping.Set(true)
					run.cancel()
				}).Disabled(run.stopping.Get)
			})
		})
	})
}
