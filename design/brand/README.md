# Brand files used by the app

See the [brand source files](../../brand/README.md) for the full SVG and PNG sets. Every shape is a filled outline; no font is needed. The name is written `tau` in prose and commands; `τau` is the logo only.

| File | Where it goes |
|---|---|
| `tau-icon-small-coral.svg` | the app icon source at 64 px and below. It was the Ember sidebar avatar before the shared layout. |
| `tau-mark-small.svg` | the 24 px monochrome sidebar mark in every palette, tinted with `fg.default` |
| `tau-wordmark.svg` | the 44 px wordmark on Start and Connect in `tau-ink` and `tau-paper` |
| `tau-wordmark-on-dark-coral.svg` | the start page and Connect, 44 px tall, in Ember and Ember Soft: a coral τ (`#e08060`) and an `fg` "au" (`#d8d0c0`) |
| `tau-wordmark-on-light-coral.svg` | the same in Ember Light: the darker Light coral τ (`#af482e`) and an `fg` "au" (`#282418`) |
| `tau-icon-coral.svg` | the Dock and app icon source, 128 px and above; the Dock badge carries the `◆` count |
| `tau-icon-dark.svg` | an alternative app icon, not the default |
| `icon/tau-icon-coral-{16,32,64,128,256,512,1024}.png` | the macOS icon set: `icon_16x16` (16), `icon_16x16@2x` and `icon_32x32` (32), `icon_32x32@2x` (64), `icon_128x128` (128), `icon_128x128@2x` and `icon_256x256` (256), `icon_256x256@2x` and `icon_512x512` (512), `icon_512x512@2x` (1024) |

Start and Connect use the same wordmark size in every palette. [`tau-ink` and `tau-paper`](../reference/ink-paper.md) tint the single-colour wordmark with `fg.default`; the Ember palettes keep their coral wordmarks. The Dock icon and its badge do not change with the palette.
