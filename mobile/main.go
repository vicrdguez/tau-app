//go:build !android && !ios

package main

import (
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Running the phone UI on a desktop always opens the offline Demo.
func main() {
	o, err := newDemo()
	if err != nil {
		log.Fatal(err)
	}
	mygo.App.SetName("Tau Phone Preview")
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{
			Title: "Tau · Phone Preview", Width: 390, Height: 780, UseContentSize: true,
			MinWidth: 320, MinHeight: 460, MaxWidth: 520,
			Content: ui.View(func() { mount(o) }),
		})
	})
	mygo.App.OnWindowAllClosed(mygo.App.Quit)
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
