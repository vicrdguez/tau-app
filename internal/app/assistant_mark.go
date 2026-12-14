package app

import (
	"math"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var assistantSpeakerStipple = assistantStipple(32)

// assistantMark is decorative. The caller supplies its accessible speaker or
// action label and whether it should move (already including Reduce Motion).
func assistantMark(variant func() Variant, size float32, moving func() bool) {
	paths := assistantSpeakerStipple
	if size != 32 {
		paths = assistantStipple(size)
	}
	el := ui.Box().Style(style.Width(size), style.Height(size), style.Shrink(0)).PassThrough(true).AccessHidden(true)
	type appearance struct {
		variant Variant
		moving  bool
	}
	look := ui.NewMemo(func() appearance { return appearance{variant(), moving()} })
	ui.Watch(look.Get, func(_, _ appearance) { el.Repaint() })
	el.Draw(func(p *ui.Painter, r ui.Rect) {
		state := look.Peek()
		angle := 0.0
		if state.moving {
			const period = 5 * time.Second
			at := float64(p.Now().UnixNano()%int64(period)) / float64(period)
			angle = .22 * math.Sin(at*2*math.Pi)
			p.RepaintAfter(time.Second / 30)
		}
		s, c := math.Sincos(angle)
		fg, muted := state.variant.Color("fg.default"), state.variant.Color("fg.muted")
		p.Transform(ui.Matrix{A: float32(c), B: float32(s), C: -float32(s), D: float32(c), X: r.X + r.W/2, Y: r.Y + r.H/2}, func() {
			for i := range paths {
				t := float32(i) / float32(len(paths)-1)
				p.FillPath(&paths[i], muted.Mix(fg, t).Alpha(.63+.37*t))
			}
		})
	})
}

// Equal-area golden-angle points preserve a fine grain at welcome size. Curl
// the lit ridges across the disk and shade by its projected depth, leaving a
// softer side and a thin lit rim rather than filling the silhouette.
func assistantStipple(size float32) [6]ui.Path {
	var paths [6]ui.Path
	radius := float64(size)/2 - .7
	n, dot := 4650, .73
	if size <= 40 {
		n, dot = 335, .62
	}
	if size <= 18 {
		n, dot = 86, .57
	}
	for i := range n {
		r := math.Sqrt((float64(i) + .5) / float64(n))
		theta := float64(i) * 2.399963229728653 // golden angle
		s, c := math.Sincos(theta)
		x, y := r*c, r*s
		z := math.Sqrt(1 - r*r)
		curl := math.Cos(2*theta + 7*r + 2*z)
		rim := math.Pow(r, 11) * (.53 + .42*math.Cos(2*theta+1))
		light := .24 + .71*math.Pow(max(0, curl), 2) + rim - .13*y - .08*x
		if size <= 40 {
			if r < .37 {
				continue // keep the eye legible at speaker and sidebar scale
			}
			light = .52 + .40*math.Pow(max(0, curl), 2) + .50*rim
		} else {
			light += .42 * math.Exp(-43*r*r)
		}
		light = min(1, max(0, light))
		paths[min(len(paths)-1, int(light*float64(len(paths))))].Circle(float32(x*radius), float32(y*radius), float32(dot*(.49+.68*light)))
	}
	if size <= 40 {
		paths[len(paths)-1].Circle(0, 0, size*.116)
	}
	return paths
}
