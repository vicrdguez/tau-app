package main

import (
	"github.com/egoist/mygo/ui"

	"tau/internal/client"
)

// Reads belong to the reader's immutable route project. Closing a viewer
// doesn't discard a download; leaving the reader drops all of its snapshots.
type figureRead struct {
	state  *ui.Signal[figureBytes]
	cancel func()
}

type figureBytes struct {
	data        client.AttachmentData // immutable, validated by GetAttachment
	unavailable bool                  // otherwise empty data means loading
}

func (p *decisionReader) figureReadReady() bool {
	m := p.a.model.Get()
	return m.WriteReady() && m.Capabilities.GetAttachment
}

func (p *decisionReader) mountFigureReads() {
	p.figureReads = make(map[client.SnapshotID]*figureRead)
	ui.OnCleanup(func() {
		for _, r := range p.figureReads {
			if r.cancel != nil {
				r.cancel()
			}
		}
		p.figureReads = nil
	})
	// A reconnect or revoked session can cancel client reads silently.
	ui.Watch(p.figureReadReady, func(ready, _ bool) {
		if !ready {
			for _, r := range p.figureReads {
				if r.cancel != nil {
					r.cancel()
					r.cancel = nil
					r.state.Set(figureBytes{unavailable: true})
				}
			}
		}
	})
}

// readFigure is the shared byte seam for trusted snapshots from this reader's
// document. Consumers observe state; only explicit Retry reruns a failed read.
func (p *decisionReader) readFigure(id client.SnapshotID) *figureRead {
	if r := p.figureReads[id]; r != nil {
		return r
	}
	r := &figureRead{state: ui.NewSignal(figureBytes{})}
	p.figureReads[id] = r
	ui.Current().Post(func() { p.fetchFigure(id) })
	return r
}

func (p *decisionReader) fetchFigure(id client.SnapshotID) {
	r := p.figureReads[id]
	if r == nil || r.cancel != nil || r.state.Peek().data.ID() != "" {
		return
	}
	r.state.Set(figureBytes{})
	// The source supplies only the snapshot ID, never a URL or project.
	cancel, err := p.a.client.GetAttachment(p.ref.Project, id, func(data client.AttachmentData, err error) {
		r.cancel = nil
		if err != nil || data.Kind() != client.AttachmentPNG {
			r.state.Set(figureBytes{unavailable: true})
			return
		}
		r.state.Set(figureBytes{data: data})
	})
	if err != nil {
		r.state.Set(figureBytes{unavailable: true})
		return
	}
	r.cancel = cancel
}

// Full-size decoded pixels belong to one inspection and aren't cached in the
// reader. A decode that finishes after dismissal must not update that viewer.
func decodePhoneFigure(read *figureRead) *ui.Signal[decodedPhoneFigure] {
	result := ui.NewSignal(decodedPhoneFigure{})
	c := ui.Current()
	active := true // read and written only on the UI thread
	ui.OnCleanup(func() { active = false })
	ui.Watch(func() string { return read.state.Get().data.Bytes() }, func(data, _ string) {
		if data == "" {
			return
		}
		go func() {
			img, err := ui.DecodeBitmap([]byte(data))
			c.Post(func() {
				if active {
					result.Set(decodedPhoneFigure{img, err != nil})
				}
			})
		}()
	})
	return result
}

type decodedPhoneFigure struct {
	bitmap *ui.Bitmap
	failed bool
}
