package home

import (
	"fmt"
	"strings"
	"sync/atomic"

	"github.com/delete-cloud/tamigo/internal/domain"
	"github.com/delete-cloud/tamigo/internal/i18n"
	"github.com/delete-cloud/tamigo/internal/ui/state"
	"github.com/delete-cloud/tamigo/internal/ui/theme"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/google/uuid"
)

// rowBuilds counts GPU and workload rows built. A sample that changes an
// item under the same key must update the kept row (ForStore), not build a
// new one; the tests hold the UI to that.
var rowBuilds struct{ gpu, workload atomic.Int64 }

var gpuMicroStyle = s.Of(
	s.FontSize(theme.FontAxis),
	theme.FTabular,
	s.TextColor(s.Palette.TextMuted),
	s.SingleLine(true),
)

// staleOpacity dims measurements that are no longer live.
func staleOpacity(stale func() bool) func() float32 {
	return func() float32 {
		if stale() {
			return 0.55
		}
		return 1
	}
}

// miniBar is a thin capsule meter; an unknown value leaves only the track.
func miniBar(frac func() float64, color func() s.Color, height float32) ui.Element {
	return ui.Box().Style(
		s.Width(s.Fill),
		s.Height(height),
		s.Radius(theme.RadiusPill),
		s.Background(theme.CFill7),
		s.Overflow(s.Clip),
	).Children(func() {
		ui.Box().Style(
			s.Height(s.Fill),
			s.Radius(theme.RadiusPill),
			theme.MeterMotion, s.Width(func() s.Length { return s.Percent(float32(clampFrac(frac()) * 100)) }),
			s.Background(color),
		)
	})
}

// toneTag is a theme.Tag whose text and tone follow live state, so a kept
// row (ForStore) can change from Running to Stalled in place.
func toneTag(text func() string, tone func() theme.Tone) ui.Element {
	return ui.Row().Style(
		s.Height(20),
		s.PaddingX(6),
		s.Radius(theme.RadiusSM),
		s.Background(func() s.Color { return tagFill(tone()) }),
		s.Align(s.Center),
		s.Shrink(0),
		s.When(theme.Compact, s.Height(24), s.PaddingX(theme.S2)),
	).Children(func() {
		ui.Text(text).Style(
			s.FontSize(theme.FontCaption),
			s.When(theme.Compact, s.FontSize(12)),
			s.FontWeight(s.Medium),
			s.TextColor(func() s.Color { return tagInk(tone()) }),
			s.SingleLine(true),
		)
	})
}

func tagFill(t theme.Tone) s.Color {
	switch t {
	case theme.ToneAccent:
		return theme.CAccentFill
	case theme.ToneOK:
		return theme.CSuccessHalo
	case theme.ToneWarn:
		return theme.CWarning.Alpha(0.14)
	case theme.ToneDanger:
		return theme.CDangerFill
	default:
		return theme.CSurfaceSunken
	}
}

func tagInk(t theme.Tone) s.Color {
	switch t {
	case theme.ToneAccent:
		return theme.CAccent
	case theme.ToneOK:
		return theme.CSuccess
	case theme.ToneWarn:
		return theme.CWarning
	case theme.ToneDanger:
		return theme.CDanger
	default:
		return s.Palette.TextMuted
	}
}

func utilColor(t gpuTile) s.Color {
	if !t.UtilKnown {
		return s.Palette.Border
	}
	return theme.UsageColor(t.Util, theme.CAccent)
}

func memColor(t gpuTile) s.Color {
	if !t.MemKnown {
		return s.Palette.Border
	}
	return theme.UsageColor(t.MemFraction()*100, theme.CSeries2)
}

func utilText(t gpuTile) string {
	if !t.UtilKnown {
		return "—"
	}
	return fmt.Sprintf("%.0f%%", t.Util)
}

// cutWatch, set by tests, hears about texts that must show whole at any
// width (VRAM totals, rates, ETAs). Nil in the app, so nothing is watched.
var cutWatch func(name string, cut ui.Reader[bool])

// mustFit reports el to cutWatch under name and returns it.
func mustFit(el ui.Element, name string) ui.Element {
	if cutWatch != nil {
		cutWatch(name, el.Truncated())
	}
	return el
}

// cardWorkloadDetail is the right-hand summary of a workload on a card:
// "62% · ETA 1h 12m", "Stalled · 62%", "1.2K games/s".
func cardWorkloadDetail(app *state.AppState, loc i18n.Locale, w domain.Workload) string {
	parts := make([]string, 0, 3)
	if w.State != "running" {
		parts = append(parts, workloadStateLabel(app, loc, w.State))
	}
	frac, ok := workloadFraction(w)
	if ok {
		parts = append(parts, formatPercentFrac(frac))
	}
	if w.State == "running" {
		switch {
		case w.ETASeconds > 0:
			parts = append(parts, app.TfLoc(loc, keyWorkloadETA, formatDurationLoc(app, loc, w.ETASeconds)))
		case !ok && w.Rate > 0:
			parts = append(parts, formatWorkloadRate(app, loc, w))
		case !ok:
			parts = append(parts, workloadStateLabel(app, loc, w.State))
		}
	}
	return strings.Join(parts, " · ")
}

// ── Monitor page and Inspector ──────────────────────────────────────────

// factMinWidth is the narrowest a fact column gets: wide enough for
// "123.0/240.0 GiB" or "12.5K samples/s", so a 320pt phone shows two
// columns and a wide card four, instead of cutting values.
const factMinWidth = 128

var factGridStyle = s.Of(
	s.Width(s.Fill),
	s.Columns(s.RepeatAutoFill(s.Fr(1).Min(factMinWidth))),
	s.Gap(theme.S3),
	s.Align(s.Start),
)

// gpuFact is theme.Fact for a fact grid cell: a caps label over a bold
// value and a small unit; name reports the value to cutWatch in tests.
func gpuFact(name, label string, value, unit func() string, dot s.Color) {
	ui.Column().Style(s.MinWidth(0), s.Gap(3)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(4), s.MinWidth(0)).Children(func() {
			if dot != (s.Color{}) {
				ui.Box().Style(s.Size(3, 9), s.Shrink(0), s.Radius(1.5), s.Background(dot))
			}
			ui.Text(strings.ToUpper(label)).Style(
				s.FontSize(theme.FontAxis), s.FontWeight(s.Medium), s.LetterSpacing(0.4),
				s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MinWidth(0),
			)
		})
		mustFit(ui.Row().Style(s.Align(s.Baseline), s.Gap(2), s.MinWidth(0)).Children(func() {
			ui.Text(value).Style(theme.ValueMotion(value),
				s.FontSize(14), s.FontWeight(s.Bold), theme.FTabular,
				s.TextColor(s.Palette.Text), s.SingleLine(true),
			)
			if unit != nil {
				ui.Text(unit).Style(
					s.FontSize(theme.FontAxis), s.FontWeight(s.Medium),
					s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
				)
			}
		}), name)
	})
}

// splitUnit splits "1234 games/s" into "1234" and "games/s", and
// "123.0/240.0 GiB" into "123.0/240.0" and "GiB"; text without a space is
// all value.
func splitUnit(text string) (string, string) {
	if i := strings.IndexByte(text, ' '); i > 0 {
		return text[:i], strings.TrimSpace(text[i+1:])
	}
	return text, ""
}

// gpuFreshness renders "Updated 12s ago", or a warning tag once the
// graphics snapshot is stale.
func gpuFreshness(app *state.AppState, loc i18n.Locale, summary func() gpuSummary, clock *telemetryClock) {
	ui.Show(func() bool { return summary().Stale }, func() {
		theme.Tag(func() string {
			sum := summary()
			if sum.CollectedAt.IsZero() {
				return app.TLoc(loc, keyGPUStale)
			}
			return app.TfLoc(loc, keyGPUStaleAgo, formatAgo(app, loc, sum.CollectedAt, clock.Now()))
		}, "", theme.TagWarning)
	}, func() {
		ui.Text(func() string {
			return app.TfLoc(loc, keyGPUUpdatedAgo, formatAgo(app, loc, summary().CollectedAt, clock.Now()))
		}).Style(theme.FHelp, theme.FTabular, s.SingleLine(true))
	})
}

// renderGPUDetail lists every GPU with use, VRAM, temperature, fan and a
// recent-use trend. inBox picks the Inspector's sunken-box header over the
// Monitor card's caps header.
func renderGPUDetail(app *state.AppState, clock *telemetryClock, hist *historyStore, mid uuid.UUID, loc i18n.Locale, inBox bool) {
	info := func() *domain.ServerStatusInfo { return app.MetricsByMachine.Get()[mid] }
	summary := ui.NewMemo(func() gpuSummary { return summarizeGPUs(info(), clock.Now()) })
	stale := func() bool { return summary.Get().Stale }

	if inBox {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2), s.MinWidth(0)).Children(func() {
			ui.Text(func() string {
				if cuda := summary.Get().CUDA; cuda != "" {
					return "NVIDIA GPU · CUDA " + cuda
				}
				return "NVIDIA GPU"
			}).Style(theme.FCaption, s.Grow(1), s.MinWidth(0))
			gpuFreshness(app, loc, summary.Get, clock)
		})
	} else {
		theme.CardHead(app.TLoc(loc, keyGPUTitle), func() {
			ui.Text(func() string {
				if cuda := summary.Get().CUDA; cuda != "" {
					return "CUDA " + cuda
				}
				return ""
			}).Style(theme.FHelp, s.SingleLine(true))
			gpuFreshness(app, loc, summary.Get, clock)
		})
	}

	ui.Box().Style(factGridStyle, s.Opacity(staleOpacity(stale))).Children(func() {
		gpuFact("gpu-count", app.TLoc(loc, keyGPUGPUs), func() string { return fmt.Sprintf("%d", summary.Get().Count) }, nil, s.Color{})
		gpuFact("gpu-avg-util", app.TLoc(loc, keyGPUAvgUtil), func() string {
			if sum := summary.Get(); sum.UtilKnown {
				return fmt.Sprintf("%.0f", sum.AvgUtil)
			}
			return "—"
		}, func() string {
			if summary.Get().UtilKnown {
				return "%"
			}
			return ""
		}, theme.CAccent)
		gpuFact("gpu-vram", app.TLoc(loc, keyGPUVRAM), func() string {
			if sum := summary.Get(); sum.MemKnown {
				v, _ := splitUnit(formatVRAMPair(sum.MemUsed, sum.MemTotal))
				return v
			}
			return "—"
		}, func() string {
			if sum := summary.Get(); sum.MemKnown {
				_, u := splitUnit(formatVRAMPair(sum.MemUsed, sum.MemTotal))
				return u
			}
			return ""
		}, theme.CSeries2)
		gpuFact("gpu-max-temp", app.TLoc(loc, keyGPUMaxTemp), func() string {
			if sum := summary.Get(); sum.TempKnown {
				return formatTempC(sum.MaxTemp)
			}
			return "—"
		}, nil, theme.COrange)
	})

	ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3), s.Opacity(staleOpacity(stale))).Children(func() {
		ui.ForStore(func() []gpuTile {
			return gpuTiles(info(), clock.Now())
		}, func(t gpuTile) string { return t.Key }, func(st *ui.Store[gpuTile]) {
			rowBuilds.gpu.Add(1)
			theme.Hairline(false)
			renderGPUDetailRow(app, hist, mid, loc, st)
		})
	})
}

func renderGPUDetailRow(app *state.AppState, hist *historyStore, mid uuid.UUID, loc i18n.Locale, st *ui.Store[gpuTile]) {
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
			ui.Text(func() string { return fmt.Sprintf("#%d", st.Get().Index) }).Style(gpuMicroStyle, s.FontSize(theme.FontCaption), s.Shrink(0))
			mustFit(ui.Text(func() string { return st.Get().Short }).Style(
				theme.FBodyStrong, s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			).TooltipTruncated(), "gpu-model")
		})
		ui.Show(func() bool { t := st.Get(); return t.TempKnown || t.Fan != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
				ui.Box().Style(s.Width(44), s.Shrink(0)).Children(func() {
					theme.CapsLabel(app.TLoc(loc, keyGPUTemp), s.Palette.TextMuted)
				})
				mustFit(ui.Text(func() string {
					t := st.Get()
					parts := make([]string, 0, 2)
					if t.TempKnown {
						parts = append(parts, formatTempC(t.Temp))
					}
					if t.Fan != "" {
						parts = append(parts, app.TfLoc(loc, keyGPUFan, t.Fan))
					}
					return strings.Join(parts, " · ")
				}).Style(
					s.FontSize(theme.FontCaption), s.FontWeight(s.Semibold), theme.FTabular,
					s.TextColor(s.Palette.Text), s.SingleLine(true), s.MinWidth(0),
				), "gpu-temp")
			})
		})
		renderMeterRow(app.TLoc(loc, keyGPUUtil),
			func() float64 { return st.Get().UtilFraction() },
			func() s.Color { return utilColor(st.Get()) },
			func() string { return utilText(st.Get()) })
		renderMeterRow(app.TLoc(loc, keyGPUVRAM),
			func() float64 { return st.Get().MemFraction() },
			func() s.Color { return memColor(st.Get()) },
			func() string {
				if t := st.Get(); t.MemKnown {
					return formatVRAMPair(t.MemUsed, t.MemTotal)
				}
				return "—"
			})
		ui.Show(func() bool {
			app.MetricsByMachine.Get()
			return len(hist.gpuSeries(mid, st.Get().Key)) > 1
		}, func() {
			theme.HistoryPills(func() []float64 {
				app.MetricsByMachine.Get()
				return hist.gpuSeries(mid, st.Get().Key)
			})
		})
	})
}

// renderMeterRow is a labeled meter whose value, color and detail follow live data.
func renderMeterRow(label string, frac func() float64, color func() s.Color, detail func() string) {
	ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
		ui.Box().Style(s.Width(44), s.Shrink(0)).Children(func() {
			theme.CapsLabel(label, s.Palette.TextMuted)
		})
		ui.Box().Style(s.Grow(1), s.MinWidth(24)).Children(func() {
			miniBar(frac, color, 6)
		})
		ui.Text(detail).Style(theme.ValueMotion(detail),
			s.FontSize(theme.FontCaption),
			s.FontWeight(s.Semibold),
			theme.FTabular,
			s.TextColor(s.Palette.Text),
			s.SingleLine(true),
			s.Shrink(0),
		)
	})
}

// renderWorkloadsDetail lists a host's workloads with state, progress,
// rate, ETA, peak VRAM, lease, rate trend and last progress / heartbeat.
// Without workloads it shows how a job can report one.
func renderWorkloadsDetail(app *state.AppState, clock *telemetryClock, mid uuid.UUID, loc i18n.Locale, inBox bool) {
	items := ui.NewMemoFunc(func() []workloadItem {
		return workloadItems(app.MetricsByMachine.Get()[mid], clock.Now())
	}, nil)
	if inBox {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
			ui.Text(app.TLoc(loc, keyWorkloadTitle)).Style(theme.FCaption, s.Grow(1), s.MinWidth(0))
			ui.Text(func() string {
				if n := len(items.Get()); n > 0 {
					return fmt.Sprintf("%d", n)
				}
				return ""
			}).Style(theme.FHelp, theme.FTabular)
		})
	} else {
		theme.CardHead(app.TLoc(loc, keyWorkloadTitle), func() {
			ui.Text(func() string {
				if n := len(items.Get()); n > 0 {
					return fmt.Sprintf("%d", n)
				}
				return ""
			}).Style(theme.FHelp, theme.FTabular)
		})
	}
	ui.Show(func() bool { return len(items.Get()) > 0 }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.S3)).Children(func() {
			ui.ForStore(items, func(it workloadItem) string { return it.Key }, func(st *ui.Store[workloadItem]) {
				rowBuilds.workload.Add(1)
				renderWorkloadDetailRow(app, clock, loc, st)
			})
		})
	}, func() {
		renderWorkloadHint(app, loc)
	})
}

// renderWorkloadHint is the empty state: one line on how to report a job.
func renderWorkloadHint(app *state.AppState, loc i18n.Locale) {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.S2)).Children(func() {
		theme.Icon(theme.IconZap, 14, s.Palette.TextMuted)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(app.TLoc(loc, keyWorkloadEmpty)).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text),
			)
			ui.Text(app.TLoc(loc, keyWorkloadEmptyD)).Style(theme.FHelp, s.Width(s.Fill))
		})
	})
}

func renderWorkloadDetailRow(app *state.AppState, clock *telemetryClock, loc i18n.Locale, st *ui.Store[workloadItem]) {
	w := func() domain.Workload { return st.Get().W }
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
			theme.DynamicStatusDot(func() theme.Tone { return workloadTone(w().State) }, 7)
			ui.Text(func() string { return w().Name }).Style(theme.FBodyStrong, s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			toneTag(func() string { return workloadStateLabel(app, loc, w().State) }, func() theme.Tone { return workloadTone(w().State) })
		})
		ui.Show(func() bool { return w().Kind != "" || w().Phase != "" }, func() {
			ui.Text(func() string {
				wl := w()
				parts := make([]string, 0, 2)
				if k := workloadKindLabel(app, loc, wl.Kind); k != "" {
					parts = append(parts, k)
				}
				if p := strings.TrimSpace(wl.Phase); p != "" {
					parts = append(parts, p)
				}
				return strings.Join(parts, " · ")
			}).Style(theme.FHelp, s.SingleLine(true), s.MaxWidth(s.Fill))
		})
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
			ui.Show(func() bool { _, ok := workloadFraction(w()); return ok }, func() {
				ui.Box().Style(s.Grow(1), s.MinWidth(24)).Children(func() {
					miniBar(func() float64 { f, _ := workloadFraction(w()); return f }, func() s.Color {
						return tagInk(workloadTone(w().State))
					}, 6)
				})
				pct := func() string { f, _ := workloadFraction(w()); return formatPercentFrac(f) }
				ui.Text(pct).Style(theme.ValueMotion(pct),
					s.FontSize(theme.FontCaption), s.FontWeight(s.Semibold), theme.FTabular,
					s.TextColor(s.Palette.Text), s.SingleLine(true), s.Shrink(0),
				)
			})
			mustFit(ui.Text(func() string { return formatWorkloadCounts(app, loc, w()) }).Style(
				theme.FHelp, theme.FTabular, s.SingleLine(true), s.Shrink(0),
			), "workload-counts")
		})
		ui.Box().Style(factGridStyle).Children(func() {
			gpuFact("workload-rate", app.TLoc(loc, keyWorkloadRate), func() string {
				v, _ := splitUnit(formatWorkloadRate(app, loc, w()))
				return v
			}, func() string {
				_, u := splitUnit(formatWorkloadRate(app, loc, w()))
				return u
			}, s.Color{})
			gpuFact("workload-eta", app.TLoc(loc, keyWorkloadETAL), func() string { return formatDurationLoc(app, loc, w().ETASeconds) }, nil, s.Color{})
			gpuFact("workload-peak", app.TLoc(loc, keyWorkloadPeak), func() string {
				if p := w().PeakVRAMMiB; p > 0 {
					v, _ := splitUnit(formatMiB(p))
					return v
				}
				return "—"
			}, func() string {
				if p := w().PeakVRAMMiB; p > 0 {
					_, u := splitUnit(formatMiB(p))
					return u
				}
				return ""
			}, s.Color{})
		})
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.S2)).Children(func() {
			theme.CapsLabel(app.TLoc(loc, keyWorkloadLease), s.Palette.TextMuted)
			ui.Box().Style(s.MinWidth(0), s.Shrink(1)).Children(func() {
				toneTag(func() string { return workloadLeaseLabel(app, loc, w()) }, func() theme.Tone { return workloadLeaseTone(w()) })
			})
		})
		ui.Show(func() bool { return len(w().Trend) > 1 }, func() {
			theme.Sparkline(func() []float64 { return w().Trend }, theme.CAccent, theme.CAccentFill)
		})
		ui.Text(func() string {
			wl := w()
			now := clock.Now()
			return app.TfLoc(loc, keyWorkloadProgAgo, formatAgo(app, loc, wl.LastProgressAt, now)) +
				" · " + app.TfLoc(loc, keyWorkloadBeatAgo, formatAgo(app, loc, wl.UpdatedAt, now))
		}).Style(theme.FHelp, theme.FTabular, s.Width(s.Fill))
	})
}
