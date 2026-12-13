// Package design embeds the source assets for the tau desktop client.
package design

import "embed"

// Keymap is the shared keymap TOML.
//
//go:embed keymap.toml
var Keymap []byte

// Tokens is the shared design tokens JSON.
//
//go:embed tokens.json
var Tokens []byte

// Fixture is the shared demo fixture JSON.
//
//go:embed fixture.json
var Fixture []byte

// Brand holds the SVG assets under brand/.
//
//go:embed brand/*.svg
var Brand embed.FS
