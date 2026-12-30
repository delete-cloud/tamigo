package theme

import (
	"fmt"
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
)

func clamp01(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func formatPercentInt(fraction float64) string {
	return fmt.Sprintf("%d%%", int(math.Round(clamp01(fraction)*100)))
}

// RingGauge draws Tamio's 40×40 circular ring gauge (Gauges.swift: RingGauge):
// 4pt hairline track, optional butt-capped cache arc in inkTertiary, round-capped
// used arc in UsageColor(used*100, CSuccess), and centered 10pt semibold tnum text.
func RingGauge(fraction, cache func() float64, empty func() bool) ui.Element {
	type snap struct {
		used   float64
		cached float64
		empty  bool
		motion bool
	}
	var cur snap
	var box ui.Element

	read := func() snap {
		var u, c float64
		var em bool
		if fraction != nil {
			u = clamp01(fraction())
		}
		if cache != nil {
			c = clamp01(cache())
			if c > 1-u {
				c = 1 - u
			}
		}
		if empty != nil {
			em = empty()
		}
		return snap{used: u, cached: c, empty: em, motion: motionAllowed()}
	}

	// Animate only the arc. The label always shows the latest measurement.
	arc := ui.NewAnimated(float32(ui.Untrack(read).used), DetailAnimation(190*time.Millisecond))
	ui.Watch(read, func(next, prev snap) {
		if next.empty || prev.empty || !next.motion {
			arc.Jump(float32(next.used))
		} else if next.used != prev.used {
			arc.Set(float32(next.used))
		}
	})
	return ui.Box().Ref(&box).Style(
		s.Size(40, 40),
		s.Shrink(0),
		s.Align(s.Center),
		s.Justify(s.Center),
		s.Dynamic(func() s.Attr {
			cur = read()
			if cur.motion {
				cur.used = float64(arc.Get())
				cur.cached = min(cur.cached, 1-cur.used)
			}
			box.Repaint()
			return s.Attr{}
		}),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		const strokeW float32 = 4
		rad := min(r.W, r.H)/2 - strokeW/2
		if rad <= 0 {
			return
		}
		p.StrokePath((&ui.Path{}).Circle(cx, cy, rad), strokeW, s.Palette.Border)
		if !cur.empty {
			p.Transform(ui.Rotation(-90).Around(cx, cy), func() {
				if cur.cached > 0.005 {
					p.StrokePath(
						(&ui.Path{}).Circle(cx, cy, rad).Cap(ui.ButtCap).Trim(float32(cur.used), float32(cur.used+cur.cached)),
						strokeW,
						CInkTertiary,
					)
				}
				if cur.used > 0.005 {
					p.StrokePath(
						(&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Trim(0, float32(cur.used)),
						strokeW,
						UsageColor(cur.used*100, CSuccess),
					)
				}
			})
		}
	}).Children(func() {
		ui.Text(func() string {
			st := read()
			if st.empty {
				return "—"
			}
			return formatPercentInt(st.used)
		}).Style(
			s.FontSize(FontAxis),
			s.FontWeight(s.Semibold),
			FTabular,
			s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true),
		)
	})
}

// LoadRings draws Tamio's three concentric 40/29/18pt load-average rings
// (Gauges.swift: LoadRings) normalized by CPU core count.
func LoadRings(load func() [3]float64, cores func() int) ui.Element {
	var vals [3]float64
	var box ui.Element

	read := func() [3]float64 {
		var l [3]float64
		if load != nil {
			l = load()
		}
		c := 1
		if cores != nil {
			if n := cores(); n > 0 {
				c = n
			}
		}
		return [3]float64{
			clamp01(l[0] / float64(c)),
			clamp01(l[1] / float64(c)),
			clamp01(l[2] / float64(c)),
		}
	}

	return ui.Box().Ref(&box).Style(
		s.Size(40, 40),
		s.Shrink(0),
		s.Dynamic(func() s.Attr {
			vals = read()
			box.Repaint()
			return s.Attr{}
		}),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		scale := min(r.W, r.H) / 40
		strokeW := float32(4) * scale
		for ring := 0; ring < 3; ring++ {
			diam := (40 - float32(ring)*11) * scale
			rad := diam/2 - strokeW/2
			if rad <= 0 {
				continue
			}
			p.StrokePath((&ui.Path{}).Circle(cx, cy, rad), strokeW, s.Palette.Border)
			v := vals[ring]
			trim := float32(math.Max(v, 0.015))
			p.Transform(ui.Rotation(-90).Around(cx, cy), func() {
				p.StrokePath(
					(&ui.Path{}).Circle(cx, cy, rad).Cap(ui.RoundCap).Trim(0, trim),
					strokeW,
					UsageColor(v*100, CSuccess),
				)
			})
		}
	})
}

// UsageBar draws Tamio's capsule progress bar on CSurfaceSunken (Charts.swift: UsageBar).
func UsageBar(fraction func() float64, color s.Color, thresholds bool, height float32) ui.Element {
	if height <= 0 {
		height = 6
	}
	if color == (s.Color{}) {
		color = CAccent
	}
	read := func() float64 {
		if fraction == nil {
			return 0
		}
		return clamp01(fraction())
	}
	return ui.Box().Style(
		s.Width(s.Fill),
		s.Height(height),
		s.Radius(RadiusPill),
		s.Background(CSurfaceSunken),
		s.Overflow(s.Clip),
	).Children(func() {
		ui.Box().Style(
			s.Height(s.Fill),
			s.Radius(RadiusPill),
			MeterMotion, s.Width(func() s.Length {
				return s.Percent(float32(read() * 100))
			}),
			s.Background(func() s.Color {
				f := read()
				if thresholds {
					return UsageColor(f*100, color)
				}
				return color
			}),
		)
	})
}

// Part is one weighted colored segment in a SplitBar.
type Part struct {
	Value float64
	Color s.Color
}

// SplitBar draws Tamio's 20pt segmented distribution bar (Charts.swift: SplitBar).
func SplitBar(parts func() []Part) ui.Element {
	var cur []Part
	var box ui.Element

	return ui.Box().Ref(&box).Style(
		s.Width(s.Fill),
		s.Height(20),
		s.Dynamic(func() s.Attr {
			if parts != nil {
				cur = parts()
			} else {
				cur = nil
			}
			box.Repaint()
			return s.Attr{}
		}),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		if len(cur) == 0 || r.W <= 0 || r.H <= 0 {
			return
		}
		var total float64
		for _, pt := range cur {
			if pt.Value > 0 && !math.IsNaN(pt.Value) && !math.IsInf(pt.Value, 0) {
				total += pt.Value
			}
		}
		if total <= 0 {
			p.Fill(r, CSurfaceSunken, RadiusSM)
			return
		}
		const gap float32 = 4
		usable := r.W - gap*float32(max(0, len(cur)-1))
		if usable <= 0 {
			return
		}
		x := r.X
		for _, pt := range cur {
			v := pt.Value
			if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
				v = 0
			}
			w := usable * float32(v/total)
			if w >= 2 {
				rad := RadiusSM
				if w < 8 {
					rad = 1
				}
				p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, pt.Color, rad)
			}
			x += w + gap
		}
	})
}

// Legend renders an 8×8 swatch, secondary label and semibold tabular value (Charts.swift: LegendItem).
func Legend(title, value string, color s.Color) ui.Element {
	return ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Box().Style(
			s.Size(8, 8),
			s.Shrink(0),
			s.Radius(2),
			s.Background(color),
		)
		ui.Text(title).Style(
			s.FontSize(FontCode),
			s.TextColor(s.Palette.TextMuted),
			s.SingleLine(true),
		)
		ui.Text(value).Style(
			s.FontSize(FontCode),
			s.FontWeight(s.Semibold),
			FTabular,
			s.TextColor(s.Palette.Text),
			s.SingleLine(true),
		)
	})
}

// HistoryPills draws Tamio's 22pt tall sparkline of 4pt-wide vertical capsules
// with 3pt spacing (ServerInspector.swift: HistoryPills).
func HistoryPills(values func() []float64) ui.Element {
	var cur []float64
	var box ui.Element

	return ui.Box().Ref(&box).Style(
		s.Width(s.Fill),
		s.Height(22),
		s.Dynamic(func() s.Attr {
			if values != nil {
				cur = values()
			} else {
				cur = nil
			}
			box.Repaint()
			return s.Attr{}
		}),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		const barW float32 = 4
		const gap float32 = 3
		step := barW + gap
		count := max(1, int(r.W/step))
		shown := cur
		if len(shown) > count {
			shown = shown[len(shown)-count:]
		}
		for i := 0; i < count; i++ {
			offset := i - (count - len(shown))
			var v float64
			active := false
			if offset >= 0 {
				v = shown[offset]
				if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
					v = 0
				}
				if v > 100 {
					v = 100
				}
				active = v > 1
			}
			h := float32(6) + float32(v)/100*14
			if h > r.H {
				h = r.H
			}
			col := s.Palette.Border
			if active {
				col = UsageColor(v, CSuccess)
			}
			x := r.X + float32(i)*step
			y := r.Y + r.H - h
			p.Fill(ui.Rect{X: x, Y: y, W: barW, H: h}, col, barW/2)
		}
	})
}

// ShareRing draws Tamio's 34×34 upload/download proportion ring (ServerInspector.swift: ShareRing).
func ShareRing(up, down func() float64) ui.Element {
	var upVal, downVal float64
	var box ui.Element

	return ui.Box().Ref(&box).Style(
		s.Size(34, 34),
		s.Shrink(0),
		s.Dynamic(func() s.Attr {
			if up != nil {
				upVal = max(0, up())
			}
			if down != nil {
				downVal = max(0, down())
			}
			box.Repaint()
			return s.Attr{}
		}),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		const strokeW float32 = 5
		rad := min(r.W, r.H)/2 - strokeW/2
		if rad <= 0 {
			return
		}
		p.StrokePath((&ui.Path{}).Circle(cx, cy, rad), strokeW, s.Palette.Border)
		total := upVal + downVal
		if total <= 0 || math.IsNaN(total) || math.IsInf(total, 0) {
			return
		}
		upShare := float32(clamp01(upVal / total))
		p.Transform(ui.Rotation(-90).Around(cx, cy), func() {
			if upShare > 0.002 {
				p.StrokePath(
					(&ui.Path{}).Circle(cx, cy, rad).Cap(ui.ButtCap).Trim(0, upShare),
					strokeW,
					COrange,
				)
			}
			if upShare < 0.998 {
				p.StrokePath(
					(&ui.Path{}).Circle(cx, cy, rad).Cap(ui.ButtCap).Trim(upShare, 1),
					strokeW,
					CSuccess,
				)
			}
		})
	})
}

// FillPill draws Tamio's 14×34 vertical mount-usage indicator (ServerInspector.swift: FillPill).
func FillPill(fraction func() float64) ui.Element {
	var frac float64
	var box ui.Element

	return ui.Box().Ref(&box).Style(
		s.Size(14, 34),
		s.Shrink(0),
		s.Dynamic(func() s.Attr {
			if fraction != nil {
				frac = clamp01(fraction())
			} else {
				frac = 0
			}
			box.Repaint()
			return s.Attr{}
		}),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, s.Palette.Border, 4)
		h := max(float32(3), r.H*float32(frac))
		if h > r.H {
			h = r.H
		}
		p.Fill(
			ui.Rect{X: r.X, Y: r.Y + r.H - h, W: r.W, H: h},
			UsageColor(frac*100, CSuccess),
			4,
		)
	})
}

// Sparkline draws a smooth monotone area + 2pt line chart using MyGo's ui/chart
// (Charts.swift: Sparkline).
func Sparkline(values func() []float64, color, fill s.Color) ui.Element {
	if color == (s.Color{}) {
		color = CAccent
	}
	if fill == (s.Color{}) {
		fill = CAccentFill
	}
	var cur []float64
	var box ui.Element

	return ui.Box().Ref(&box).Style(
		s.Width(s.Fill),
		s.Height(44),
		s.Dynamic(func() s.Attr {
			if values != nil {
				cur = values()
			} else {
				cur = nil
			}
			box.Repaint()
			return s.Attr{}
		}),
	).Draw(func(p *ui.Painter, r ui.Rect) {
		n := len(cur)
		if n < 2 || r.W <= 0 || r.H <= 0 {
			return
		}
		maxV := 0.0001
		for _, v := range cur {
			if !math.IsNaN(v) && !math.IsInf(v, 0) && v > maxV {
				maxV = v
			}
		}
		top := maxV * 1.15
		xs := make([]float32, n)
		ys := make([]float32, n)
		lo := make([]float32, n)
		for i, v := range cur {
			xs[i] = float32(i) / float32(n-1)
			ys[i] = float32(clamp01(v / top))
		}
		inset := ui.Rect{X: r.X, Y: r.Y + 2, W: r.W, H: max(1, r.H-4)}
		area := chart.Area(inset, xs, lo, ys, chart.CurveMonotone)
		p.FillPath(area, fill)
		line := chart.Line(inset, xs, ys, chart.CurveMonotone)
		p.StrokePath(line, 2, color)
	})
}

// CoreTile draws one 44pt per-CPU-core tile (Charts.swift: CoreTile).
func CoreTile(index int, pct func() float64) ui.Element {
	read := func() float64 {
		if pct == nil {
			return 0
		}
		return clampPercent(pct())
	}
	return ui.ZStack().Style(
		s.Width(s.Fill),
		s.Height(44),
		s.Radius(8),
		s.Background(CSurfaceSunken),
		s.Overflow(s.Clip),
	).Children(func() {
		ui.Box().Style(
			s.Position(s.Absolute),
			s.Left(0),
			s.Right(0),
			s.Bottom(0),
			s.Height(func() s.Length {
				return s.Percent(float32(read()))
			}),
			s.Background(func() s.Color {
				return UsageColor(read(), CAccent).Alpha(0.85)
			}),
		)
		ui.Row().Style(
			s.Width(s.Fill),
			s.Justify(s.SpaceBetween),
			s.PaddingX(5),
			s.PaddingTop(4),
		).Children(func() {
			textCol := func() s.Color {
				if read() > 70 {
					return COnAccent
				}
				return s.Palette.TextMuted
			}
			ui.Text(fmt.Sprintf("%d", index)).Style(
				s.FontSize(9),
				s.FontWeight(s.Medium),
				FTabular,
				s.TextColor(textCol),
			)
			ui.Text(func() string {
				return fmt.Sprintf("%d", int(math.Round(read())))
			}).Style(
				s.FontSize(9),
				s.FontWeight(s.Medium),
				FTabular,
				s.TextColor(textCol),
			)
		})
	})
}

// MetricView renders a baseline-aligned number with optional unit (Metric.swift: MetricView).
func MetricView(value, unit func() string, xl bool) ui.Element {
	valStyle := FMetricMD
	unitSize := float32(12)
	if xl {
		valStyle = FMetricXL
		unitSize = FontBody
	}
	valFn := value
	if valFn == nil {
		valFn = func() string { return "—" }
	}
	return ui.Row().Style(s.Align(s.Baseline), s.Gap(S1)).Children(func() {
		ui.Text(valFn).Style(valStyle, s.SingleLine(true))
		if unit != nil {
			ui.Text(unit).Style(
				s.FontSize(unitSize),
				s.FontWeight(s.Medium),
				s.TextColor(s.Palette.Text),
				s.SingleLine(true),
			)
		}
	})
}

// Fact renders Tamio's inspector micro-metric: uppercase 10pt label (with optional
// 3×9 vertical color pill) over a 14pt bold tabular value and optional 10pt unit.
func Fact(label string, value, unit func() string, dot s.Color) ui.Element {
	valFn := value
	if valFn == nil {
		valFn = func() string { return "—" }
	}
	upper := strings.ToUpper(label)
	return ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
			if dot != (s.Color{}) {
				ui.Box().Style(
					s.Size(3, 9),
					s.Shrink(0),
					s.Radius(1.5),
					s.Background(dot),
				)
			}
			ui.Text(upper).Style(
				s.FontSize(FontAxis),
				s.FontWeight(s.Medium),
				s.LetterSpacing(0.4),
				s.TextColor(s.Palette.TextMuted),
				s.SingleLine(true),
			)
		})
		ui.Row().Style(s.Align(s.Baseline), s.Gap(2)).Children(func() {
			ui.Text(valFn).Style(
				s.FontSize(14),
				s.FontWeight(s.Bold),
				FTabular,
				s.TextColor(s.Palette.Text),
				s.SingleLine(true),
			)
			if unit != nil {
				ui.Text(unit).Style(
					s.FontSize(FontAxis),
					s.FontWeight(s.Medium),
					s.TextColor(s.Palette.TextMuted),
					s.SingleLine(true),
				)
			}
		})
	})
}
