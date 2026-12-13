package app

import (
	"encoding/json"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"tau/design"
)

const (
	floatSide           = 12
	floatBottom         = 10
	floatClearance      = 12
	floatWindowFraction = 0.4
)

// floatLayout supplies one stage's persistent page and the slots of its one
// float. Open and Motion (default on) are reactive reads. Page and Body are
// required; Title and Foot are optional. Keep the slot data available through
// the exit spring; the panel stays mounted until its edge settles.
type floatLayout struct {
	Open, Motion            func() bool
	Page, Title, Body, Foot func()
	PanelStyle              []style.Attr // paint styles for the frame, independent of slot layout

	// Reveal runs after setting the page's reserved bottom space but before
	// layout (also on open and resize). The caller owns the pinned target and its
	// scroll policy, including any scroll restoration as the panel recedes.
	// For a list, call Reveal on the pinned row without a second animation:
	// the shortened viewport already follows the spring.
	Reveal func(reserved float32)
}

// floatStage fills its share of the shell. The caller can style its surface
// and place it beside the sidebar and above the window footer. It does not
// route keys or choose where focus goes on open.
func floatStage(l floatLayout) ui.Element {
	window := ui.Current().Size()
	stage := ui.Column().Style(style.Grow(1), style.AlignSelf(style.Stretch), style.MinWidth(0), style.MinHeight(0), style.Overflow(style.Clip))
	stageSize := stage.Size()
	capHeight := func() float32 {
		return max(0, min(window.Get().Height*floatWindowFraction, stageSize.Get().Height-floatBottom-floatClearance))
	}
	natural := ui.NewSignal(float32(0))
	layoutHeight := func() float32 { return min(natural.Get(), capHeight()) }
	edge := ui.NewAnimated(0, ui.Animation{Spring: floatPanelSpring})
	height := func() float32 { return min(max(0, edge.Get()), capHeight()) }
	space := func() float32 {
		if h := height(); h > 0 {
			return h + floatBottom + floatClearance
		}
		return 0
	}
	var page ui.Element
	stage.Children(func() {
		page = ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip)).Children(l.Page)
		ui.Show(func() bool { return l.Open() || edge.Get() > 0 }, func() {
			floatPanel(l, height, layoutHeight, natural)
		})
	})

	type goal struct {
		height float32
		motion bool
	}
	ui.Watch(func() goal {
		g := goal{motion: l.Motion == nil || l.Motion()}
		if l.Open() {
			g.height = layoutHeight()
		}
		return g
	}, func(g, _ goal) {
		if g.motion {
			edge.Set(g.height) // mygo also honors the platform's Reduce Motion.
		} else {
			edge.Jump(g.height)
		}
	})
	type viewport struct {
		reserved      float32
		open          bool
		window, stage ui.Size
	}
	ui.Watch(func() viewport {
		return viewport{space(), l.Open(), window.Get(), stageSize.Get()}
	}, func(v, prev viewport) {
		// Mark the new page layout before revealing a row. An independent
		// style binding can run after Reveal and leave it using the old edge.
		if v.reserved != prev.reserved {
			page.Style(style.MarginBottom(v.reserved))
		}
		if l.Reveal != nil && (v.open || v.reserved > 0 || prev.reserved > 0) {
			l.Reveal(v.reserved)
		}
	})
	return stage
}

func floatPanel(l floatLayout, visibleHeight, layoutHeight func() float32, natural *ui.Signal[float32]) {
	closed := func() bool { return !l.Open() }
	ui.Column().Style(style.Position(style.Absolute), style.Left(floatSide), style.Right(floatSide),
		style.Bottom(floatBottom), style.Height(visibleHeight)).Disabled(closed).DimDisabled(false).AccessHidden(closed).Children(func() {
		// Decoration does not change the slot heights and can cast an upward shadow.
		ui.Box().Style(style.Background(style.Palette.Surface)).Style(l.PanelStyle...).Style(
			style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0))
		ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip)).Children(func() {
			ui.Column().Style(style.MinHeight(layoutHeight), style.Grow(1)).Children(func() {
				title := ui.Column().Style(style.Shrink(0), style.PaddingTop(12), style.PaddingX(24))
				if l.Title != nil {
					title.Children(l.Title)
				}
				var body ui.Element
				ui.ScrollView().Style(style.Grow(1), style.MinHeight(0)).Children(func() {
					body = ui.Column().Style(style.Shrink(0)).Children(l.Body)
				})
				foot := ui.Column().Style(style.Shrink(0), style.PaddingBottom(10), style.PaddingX(24))
				if l.Foot != nil {
					foot.Children(l.Foot)
				}
				t, b, f := title.Size(), body.Size(), foot.Size()
				ui.Watch(func() float32 { return t.Get().Height + b.Get().Height + f.Get().Height },
					func(h, _ float32) { natural.Set(h) })
			})
		})
	})
	ui.OnCleanup(func() { natural.Set(0) })
}

var floatPanelSpring = func() ui.SpringOptions {
	var tokens struct {
		MotionMS    struct{ Panel int }      `json:"motion_ms"`
		MotionCurve struct{ Bounce float64 } `json:"motion_curve"`
	}
	if err := json.Unmarshal(design.Tokens, &tokens); err != nil {
		panic(err)
	}
	if tokens.MotionMS.Panel <= 0 {
		panic("design tokens: missing panel spring duration")
	}
	return ui.SpringOptions{Duration: time.Duration(tokens.MotionMS.Panel) * time.Millisecond, Bounce: tokens.MotionCurve.Bounce}
}()
