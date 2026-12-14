package main

import "tau/internal/client"

type startRoute struct{ project client.ProjectID }

func (r startRoute) view(a *app) {
	a.start(r.project)
}

type conversationRoute struct {
	ref   client.ConvRef
	input client.WriteID // optional ID chosen in Recent writes
}

func (r conversationRoute) view(a *app) {
	a.conversation(r.ref, conversationReader{input: r.input})
}
