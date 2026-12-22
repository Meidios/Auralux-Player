package main

import "fmt"

// Both backends consume the same panel layout. A failed EndDraw replays
// the complete panel immediately, including its opaque background.
type panelPainter struct {
	app    *App
	dc     uintptr
	native *nativeCanvas
}

func (a *App) paintPanel(dc uintptr, r RECT, render func(panelPainter)) {
	// Separate DC targets keep BindDC from resizing the same backing surface
	// between 20 Hz meter and 30 Hz transport passes.
	backend := &a.canvas
	if r == a.layout.Meter {
		backend = &a.meterCanvas
	}
	if r == a.layout.FileInfo {
		backend = &a.infoCanvas
	}
	if !backend.draw(dc, r, a.currentDPI(), func(c *nativeCanvas) { render(panelPainter{a, dc, c}) }) {
		render(panelPainter{a, dc, nil})
	}
}
func (p panelPainter) solid(r RECT, col uint32, radius int32) {
	if p.native != nil {
		p.native.solid(r, col, float32(radius))
		return
	}
	if radius > 0 {
		fillRound(p.dc, r, radius, col)
	} else {
		fill(p.dc, r, col)
	}
}

const (
	alignLeft = iota
	alignRight
	alignCenter
)

func (p panelPainter) label(r RECT, s string, col uint32, size, weight, align int) {
	if p.native != nil {
		p.native.label(r, s, col, size, weight, align)
		return
	}
	f := p.app.fontSmall
	if size >= 20 {
		f = p.app.fontMetric
	} else if size >= 15 {
		f = p.app.fontSection
	}
	flags := []uint32{DT_LEFT, DT_RIGHT, DT_CENTER}
	text(p.dc, s, r, f, col, flags[align]|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
}

func (p panelPainter) readout(r RECT, s string, col uint32, size, weight, alignment int) {
	if p.native != nil {
		p.native.drawText(r, s, col, textStyle{size, weight, alignment, true})
		return
	}
	f := p.app.fontNumber
	if size >= 18 && rectW(r) >= int32(len(s)*11) {
		f = p.app.fontMetric
	}
	flags := [...]uint32{DT_LEFT, DT_RIGHT, DT_CENTER}
	text(p.dc, s, r, f, col, flags[alignment]|DT_VCENTER|DT_SINGLELINE)
}

type meterItem struct {
	name, value, unit string
	color             uint32
}

func (a *App) meterItems() [6]meterItem {
	peak, tp := maxf(ampToDB(a.peakL), ampToDB(a.peakR)), a.truePeak
	i, s, m, lra := a.lufsI, a.lufsS, a.lufsM, a.lra
	if a.meterDisplayInit {
		peak, tp = a.meterDisplayPeak, a.meterDisplayTruePeak
		i, s, m, lra = a.meterDisplayI, a.meterDisplayS, a.meterDisplayM, a.meterDisplayLRA
	}
	items := [6]meterItem{
		{"Sample Peak", dbText(peak), "dBFS", metricColor(peak, 0)},
		{"True Peak", dbText(tp), "dBTP", metricColor(tp, -.1)},
		{"Integrated", dbText(i), "LUFS", cWarn},
		{"Short Term", dbText(s), "LUFS", cReady},
		{"Momentary", dbText(m), "LUFS", cLink},
		{"Range", "--", "LU", cMuted},
	}
	if a.meterDisplayInit {
		if a.displayWindow.shortI {
			items[2].value, items[2].unit, items[2].color = "<400", "ms", cMuted
		}
		if a.displayWindow.shortLRA {
			items[5].value, items[5].unit = "<3.1", "s"
			if a.displayWindow.legacyLRA {
				items[5].value = "<4"
			}
		} else if a.displayWindow.validLRA {
			items[5].value, items[5].color = fmt.Sprintf("%.1f", lra), cText
		}
	}
	return items
}
func (a *App) drawMeterPanel(dc uintptr) {
	r := a.layout.Meter
	w := rectW(r)
	items := a.meterItems()
	a.paintPanel(dc, r, func(p panelPainter) {
		p.solid(r, cPanel, 0)
		p.label(makeRect(r.Left+41, r.Top, 64, sectionHeight), "Meters", cText, 15, 600, alignLeft)
		if a.frame.live {
			p.label(makeRect(r.Left+106, r.Top, 41, sectionHeight), "LIVE", cReady, 12, 600, alignLeft)
		}
		reset := a.layout.ResetBtn
		bg := a.feedback(reset, cCard, false)
		if a.themeMode == 1 {
			p.solid(reset, cBorder, controlRadius)
			p.solid(inflateRect(reset, -1, -1), bg, controlRadius-1)
		} else {
			p.solid(reset, bg, controlRadius)
		}
		p.label(reset, "Reset", cText, 13, 500, alignCenter)
		inner := RECT{r.Left + panelInset, r.Top + sectionHeight + 4, r.Right - panelInset, r.Bottom - 38}
		h := rectH(inner) / 3
		cw := rectW(inner) / 2
		for k, item := range items {
			if h < 65 {
				row := int32(k) * rectH(inner) / 6
				y := inner.Top + row
				rh := int32(k+1)*rectH(inner)/6 - row
				p.label(makeRect(inner.Left, y, rectW(inner)-108, rh), item.name, cMuted, 13, 400, alignLeft)
				p.readout(makeRect(inner.Right-106, y, 66, rh), item.value, item.color, 16, 600, alignRight)
				p.label(makeRect(inner.Right-36, y, 36, rh), item.unit, cFaint, 12, 400, alignRight)
				continue
			}
			x := inner.Left + int32(k%2)*(cw+6)
			y := inner.Top + int32(k/2)*h
			if k >= 2 && k%2 == 0 {
				p.solid(makeRect(inner.Left, y, rectW(inner), 1), cEdge, 0)
			}
			dy := y + (h-54)/2
			size := 24
			if cw < 121 || h < 70 {
				size = 20
			}
			if cw < 106 {
				size = 18
			}
			p.label(makeRect(x, dy, cw-6, 20), item.name, cMuted, 13, 500, alignLeft)
			if len(item.value) > 5 && cw < 127 {
				size = 16
			}
			if cw < 130 {
				// Stack the units at compact widths. Reserve full
				// width for signed six-character readings and the decimal point.
				size = min(22, size)
				p.readout(makeRect(x, dy+19, cw-8, 26), item.value, item.color, size, 600, alignLeft)
				p.label(makeRect(x, dy+43, cw-8, 15), item.unit, cFaint, 11, 400, alignLeft)
			} else {
				valueW := cw - 43
				p.readout(makeRect(x, dy+20, valueW, 32), item.value, item.color, size, 600, alignLeft)
				p.label(makeRect(x+valueW, dy+26, 36, 24), item.unit, cFaint, 12, 400, alignRight)
			}
		}
		p.solid(makeRect(r.Left+panelInset, r.Bottom-38, w-2*panelInset, 1), cEdge, 0)
		col := cMuted
		if a.clips > 0 {
			col = cDanger
		}
		p.label(makeRect(r.Left+panelInset, r.Bottom-38, 110, 38), "Sample overs", col, 13, 500, alignLeft)
		p.readout(makeRect(r.Left+w/2, r.Bottom-38, w/2-panelInset, 38), fmt.Sprint(a.clips), col, 15, 600, alignRight)
	})
	a.vector(dc, "work_meter", "work_meter", makeRect(r.Left+panelInset, r.Top, 20, sectionHeight), 18, cMuted)
}
