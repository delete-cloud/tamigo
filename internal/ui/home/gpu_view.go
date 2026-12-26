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

// cardWorkloadRows is how many workloads a home card lists before "+N more".
const cardWorkloadRows = 2

var (
	gpuTileGridStyle = s.Of(
		s.Width(s.Fill),
		s.Columns(s.RepeatAutoFill(s.Fr(1).Min(68))),
		s.Gap(6),
	)
	gpuTileGridDenseStyle = s.Of(
		s.Width(s.Fill),
		s.Columns(s.RepeatAutoFill(s.Fr(1).Min(40))),
		s.Gap(4),
	)
	gpuTileStyle = s.Of(
		s.MinWidth(0),
		s.PaddingX(6),
		s.PaddingY(5),
		s.Gap(3),
		s.Radius(theme.RadiusSM+2),
		s.Background(theme.CSurfaceSunken),
	)
	gpuNumStyle = s.Of(
		s.FontSize(theme.FontBody),
		s.FontWeight(s.Semibold),
		theme.FTabular,
		s.TextColor(s.Palette.Text),
		s.SingleLine(true),
	)
	gpuMicroStyle = s.Of(
		s.FontSize(theme.FontAxis),
		theme.FTabular,
		s.TextColor(s.Palette.TextMuted),
		s.SingleLine(true),
	)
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
			s.Width(func() s.Length { return s.Percent(float32(clampFrac(frac()) * 100)) }),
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

// ── Home status card ────────────────────────────────────────────────────

// gpuCardMode is how a home card lays out its GPUs.
type gpuCardMode int

const (
	gpuCardSingle gpuCardMode = iota + 1 // the model, then one row of values
	gpuCardTiles                         // a digest, then a tile per GPU
	gpuCardDense                         // a digest, then narrow tiles
)

func cardModeFor(n int) gpuCardMode {
	switch {
	case n == 1:
		return gpuCardSingle
	case n > denseGPUThreshold:
		return gpuCardDense
	default:
		return gpuCardTiles
	}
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

var gpuCaptionStyle = s.Of(
	s.FontSize(theme.FontCaption),
	s.FontWeight(s.Semibold),
	s.LetterSpacing(theme.CapsTracking),
	s.TextColor(s.Palette.TextMuted),
	s.SingleLine(true),
	s.Shrink(0),
)

// renderCardGPU shows a host's GPUs on a home card. One GPU (the common
// case) shows its model and a single row of use, VRAM and temperature, so
// nothing is said twice; several show a digest and a tile per GPU, side by
// side. Hosts without detected GPUs show nothing. Kept as the card-level GPU
// section renderer; the default compact card face stays clean per home-spec
// and mounts GPU details in the compact inspector instead.
func renderCardGPU(app *state.AppState, clock *telemetryClock, mid uuid.UUID) {
	info := func() *domain.ServerStatusInfo { return app.MetricsByMachine.Get()[mid] }
	hasGPU := ui.NewMemo(func() bool { return gpuCount(info()) > 0 })
	ui.Show(hasGPU, func() {
		summary := ui.NewMemo(func() gpuSummary { return summarizeGPUs(info(), clock.Now()) })
		stale := func() bool { return summary.Get().Stale }
		staleTag := func() {
			ui.Show(stale, func() {
				theme.Tag(func() string { return app.T(keyGPUStale) }, "", theme.TagWarning)
			})
		}
		mode := ui.NewMemo(func() gpuCardMode { return cardModeFor(gpuCount(info())) })
		ui.DynamicOn(mode.Get, func(m gpuCardMode) {
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
					if m == gpuCardSingle {
						ui.Text(func() string { return app.T(keyGPUTitle) }).Style(gpuCaptionStyle)
						mustFit(ui.Text(func() string {
							if tiles := gpuTiles(info(), clock.Now()); len(tiles) > 0 {
								return tiles[0].Short
							}
							return ""
						}).Style(
							s.FontSize(theme.FontCaption), s.FontWeight(s.Medium), s.TextColor(s.Palette.Text),
							s.SingleLine(true), s.Grow(1), s.MinWidth(0),
						).TooltipTruncated(), "card-model")
						staleTag()
						return
					}
					ui.Text(func() string { return app.Tf(keyGPUCount, summary.Get().Count) }).Style(gpuCaptionStyle)
					ui.Spacer()
					ui.Show(stale, func() {
						theme.Tag(func() string { return app.T(keyGPUStale) }, "", theme.TagWarning)
					}, func() {
						ui.Text(func() string { return gpuSummaryLine(summary.Get()) }).Style(
							s.FontSize(theme.FontCaption), s.FontWeight(s.Medium), theme.FTabular,
							s.TextColor(s.Palette.Text), s.SingleLine(true), s.MinWidth(0),
						).TooltipTruncated()
					})
				})
				attrs := []s.Attr{s.Width(s.Fill), s.MinWidth(0), s.Opacity(staleOpacity(stale))}
				switch m {
				case gpuCardTiles:
					attrs = append(attrs, gpuTileGridStyle)
				case gpuCardDense:
					attrs = append(attrs, gpuTileGridDenseStyle)
				}
				ui.Box().Style(attrs...).Children(func() {
					ui.ForStore(func() []gpuTile {
						return gpuTiles(info(), clock.Now())
					}, func(t gpuTile) string { return t.Key }, func(st *ui.Store[gpuTile]) {
						rowBuilds.gpu.Add(1)
						if m == gpuCardSingle {
							renderGPUWideTile(app, st)
							return
						}
						renderGPUTile(app, st, m == gpuCardDense)
					})
				})
			})
		})
	})
}

// gpuTileLabel is what assistive technology reads for a GPU on a card.
func gpuTileLabel(app *state.AppState, t gpuTile) string {
	parts := []string{app.Tf(keyGPUTileLabel, t.Index), utilText(t)}
	if t.MemKnown {
		parts = append(parts, formatVRAMPair(t.MemUsed, t.MemTotal))
	}
	if t.TempKnown {
		parts = append(parts, formatTempC(t.Temp))
	}
	return strings.Join(parts, ", ")
}

// renderGPUWideTile is a single-GPU host's one row: use, the use and VRAM
// bars, then temperature over VRAM used/total.
func renderGPUWideTile(app *state.AppState, st *ui.Store[gpuTile]) {
	tile := ui.Row().Style(gpuTileStyle, s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.S2), s.PaddingX(theme.S2))
	tile.Label(func() string { return gpuTileLabel(app, st.Get()) })
	tile.Children(func() {
		ui.Text(func() string { return utilText(st.Get()) }).Style(gpuNumStyle, s.Shrink(0), s.MinWidth(40))
		ui.Column().Style(s.Grow(1), s.MinWidth(24), s.Gap(4)).Children(func() {
			miniBar(func() float64 { return st.Get().UtilFraction() }, func() s.Color { return utilColor(st.Get()) }, 4)
			miniBar(func() float64 { return st.Get().MemFraction() }, func() s.Color { return memColor(st.Get()) }, 4)
		})
		ui.Column().Style(s.Align(s.End), s.Shrink(0), s.Gap(1)).Children(func() {
			mustFit(ui.Text(func() string {
				if t := st.Get(); t.TempKnown {
					return formatTempC(t.Temp)
				}
				return "—"
			}).Style(gpuMicroStyle), "card-temp")
			mustFit(ui.Text(func() string {
				if t := st.Get(); t.MemKnown {
					return formatVRAMPair(t.MemUsed, t.MemTotal)
				}
				return "—"
			}).Style(gpuMicroStyle), "card-vram")
		})
	})
}

// renderGPUTile is one GPU on a home card: use and temperature, use and
// VRAM bars, index and VRAM. Dense tiles keep only use and the two bars so
// eight fit two rows on a 240pt card.
func renderGPUTile(app *state.AppState, st *ui.Store[gpuTile], dense bool) {
	tile := ui.Column().Style(gpuTileStyle)
	tile.Label(func() string { return gpuTileLabel(app, st.Get()) })
	tile.Children(func() {
		if dense {
			ui.Text(func() string { return utilText(st.Get()) }).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(s.Semibold), theme.FTabular,
				s.TextColor(s.Palette.Text), s.SingleLine(true),
			)
			miniBar(func() float64 { return st.Get().UtilFraction() }, func() s.Color { return utilColor(st.Get()) }, 3)
			miniBar(func() float64 { return st.Get().MemFraction() }, func() s.Color { return memColor(st.Get()) }, 3)
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Baseline), s.Gap(4)).Children(func() {
			ui.Text(func() string { return utilText(st.Get()) }).Style(gpuNumStyle, s.Shrink(0))
			ui.Spacer()
			ui.Text(func() string {
				if t := st.Get(); t.TempKnown {
					return fmt.Sprintf("%.0f°", t.Temp)
				}
				return ""
			}).Style(gpuMicroStyle, s.MinWidth(0))
		})
		miniBar(func() float64 { return st.Get().UtilFraction() }, func() s.Color { return utilColor(st.Get()) }, 3)
		miniBar(func() float64 { return st.Get().MemFraction() }, func() s.Color { return memColor(st.Get()) }, 3)
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(4)).Children(func() {
			ui.Text(func() string { return fmt.Sprintf("#%d", st.Get().Index) }).Style(gpuMicroStyle, s.Shrink(0))
			ui.Spacer()
			ui.Text(func() string {
				if t := st.Get(); t.MemKnown {
					return formatVRAMShort(t.MemUsed, t.MemTotal)
				}
				return "—"
			}).Style(gpuMicroStyle, s.MinWidth(0))
		})
	})
}

// renderCardWorkloads lists a host's most relevant workloads on a home card:
// state, name, progress, ETA. Nothing shows without workloads. Kept alongside
// renderCardGPU for card-level sections; the default compact card face mounts
// workload details in the compact inspector instead.
func renderCardWorkloads(app *state.AppState, clock *telemetryClock, mid uuid.UUID) {
	items := ui.NewMemoFunc(func() []workloadItem {
		return workloadItems(app.MetricsByMachine.Get()[mid], clock.Now())
	}, nil)
	has := ui.NewMemo(func() bool { return len(items.Get()) > 0 })
	ui.Show(has, func() {
		ui.DynamicOn(app.Locale.Get, func(loc i18n.Locale) {
			ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(6)).Children(func() {
				ui.ForStore(func() []workloadItem {
					list := items.Get()
					return list[:min(len(list), cardWorkloadRows)]
				}, func(it workloadItem) string { return it.Key }, func(st *ui.Store[workloadItem]) {
					rowBuilds.workload.Add(1)
					renderCardWorkloadRow(app, loc, st)
				})
				ui.Show(func() bool { return len(items.Get()) > cardWorkloadRows }, func() {
					ui.Text(func() string {
						return app.TfLoc(loc, keyWorkloadMore, len(items.Get())-cardWorkloadRows)
					}).Style(theme.FHelp, s.SingleLine(true))
				})
			})
		})
	})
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

func renderCardWorkloadRow(app *state.AppState, loc i18n.Locale, st *ui.Store[workloadItem]) {
	w := func() domain.Workload { return st.Get().W }
	ui.Column().Style(s.Width(s.Fill), s.MinWidth(0), s.Gap(3)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
			theme.DynamicStatusDot(func() theme.Tone { return workloadTone(w().State) }, 6)
			ui.Text(func() string { return w().Name }).Style(
				s.FontSize(theme.FontCaption), s.FontWeight(s.Medium), s.TextColor(s.Palette.Text),
				s.SingleLine(true), s.Grow(1), s.MinWidth(0),
			)
			ui.Text(func() string { return cardWorkloadDetail(app, loc, w()) }).Style(
				s.FontSize(theme.FontCaption), theme.FTabular, s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true), s.Shrink(0), s.MaxWidth(s.Percent(62)),
			)
		})
		ui.Show(func() bool { _, ok := workloadFraction(w()); return ok }, func() {
			miniBar(func() float64 { f, _ := workloadFraction(w()); return f }, func() s.Color {
				return tagInk(workloadTone(w().State))
			}, 3)
		})
	})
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
			ui.Text(value).Style(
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
		ui.Text(detail).Style(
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
				ui.Text(func() string { f, _ := workloadFraction(w()); return formatPercentFrac(f) }).Style(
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
