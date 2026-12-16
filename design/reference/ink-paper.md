# tau-ink and tau-paper

`tau-ink` is the default dark palette. `tau-paper` is its light companion. These palettes supplied the [shared desktop layout](visual-language.md), which the Ember palettes also use.

## What to take from [Sanrok Studio](https://sanrok.studio/)

- **One continuous surface.** In Ink and Paper, the page, sidebar, and reading pane share a background. All palettes keep the same thin divider between columns and separate groups by space rather than boxes.
- **A quiet hierarchy.** Set the largest type in a light weight. Use smaller, darker or brighter text for actions and softer text for timestamps. Keep the brand in the same ink as the text.
- **Navigation as an outline.** Project names open their pages. Separate chevrons fold projects and conversation branches. Guides connect only the visible descendants of an expanded conversation. A subtle fill marks the current row or its visible ancestor.
- **An obvious way back.** Mirror the reference’s sun and moon in the header. The icon shows which appearance a click will open.

## Palette

The first four pairs come from the reference. Tau uses stronger secondary text and current rows so small labels and state changes stay legible in a busy workspace. The full palette, including syntax colours, lives in [tokens.json](../tokens.json).

| Role | `tau-ink` | `tau-paper` |
| --- | --- | --- |
| Canvas | `#1E2829` | `#EDEAE6` |
| Text and brand | `#E6E2DC` | `#293B3C` |
| Hairline | `#3A4748` | `#CAC6BF` |
| Hover | `#273233` | `#E3DFDA` |
| Secondary text | `#A0AAAD` | `#556164` |
| Current sidebar row | `#293435` | `#DEDBD5` |
| Attention | `#F6F2EA` | `#192D2E` |
| Success | `#B0C9AE` | `#3E5F40` |
| Failure | `#E3A19B` | `#913F38` |

The active decision reverses foreground and background. Keep status words and symbols alongside colour. Reserve the strongest outlines for keyboard focus. Body text, labels, and syntax need at least 4.5∶1 contrast on their usual surfaces. A fill carrying a state by itself needs at least 1.15∶1 against its surroundings.

## Shared type and spacing

The reference uses Helvetica Neue. Tau uses [Iosevka Aile](https://github.com/be5invis/Iosevka) for chrome, prose, and light page titles. Monospaced Iosevka keeps code, shortcuts, IDs, and fixed numeric columns aligned. See the [type scale](visual-language.md#2-type) and [layout](visual-language.md#1-layout) for the shared measurements.

## Trying the pair

Run `nix run .#demo` from the checkout to start in `tau-ink`. The sun opens `tau-paper` and the moon returns to `tau-ink`. See [local settings](../../README.md#local-settings) for the full palette cycle and save behaviour.
