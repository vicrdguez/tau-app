# tau-ink and tau-paper

`tau-ink` is the default dark appearance. `tau-paper` is its light companion. Switch between them with the sun or moon in the header. Both keep the same type, measurements, and navigation.

## What to take from [Sanrok Studio](https://sanrok.studio/)

- **One continuous surface.** The page, sidebar, and reading pane share a background. A single thin rule separates columns. Leave space between groups and keep the content itself unboxed.
- **A quiet hierarchy.** Set the largest type in a light weight. Use smaller, darker or brighter text for actions and softer text for timestamps. Keep the brand in the same ink as the text.
- **Navigation as an outline.** A chevron on each project heading expands or collapses its open items. A vertical guide connects the visible items below it, stopping at the last branch. A subtle fill marks the current row.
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

## Type and spacing

The reference uses Helvetica Neue and a compact sans-serif scale. Tau uses [Iosevka Aile](https://github.com/be5invis/Iosevka) for its narrow, proportional letterforms. Plain Iosevka keeps code, shortcuts, and numeric columns aligned.

| Element | Treatment |
| --- | --- |
| Page title | Aile Light, 24 px on a 30 px line |
| Main navigation | Aile Regular, 15 px in a 28 px row |
| Reading and writing | Aile Regular, 14 px on a 21 px line |
| Project and section labels | 14 px and 13 px respectively |
| Keyboard shortcuts | Iosevka Medium, 11.5 px on a 16 px line |

Keep the 248 px sidebar and the 44 px header. Inset sidebar groups by 14 px and child rows by another 24 px. Use 1 px dividers and 4 px corners on the current navigation row, shortcut labels, text inputs, and floating panels. At narrower widths, let the sidebar collapse and leave the appearance switch in the header.

## Trying the pair

Run `nix run .#demo` from the checkout to start in `tau-ink`. The sun opens `tau-paper` and the moon returns to `tau-ink`. In a regular profile, open Settings with `⌘,` or `:settings` to choose any theme. Changes save immediately. A manual `theme = "tau-ink"` or `theme = "tau-paper"` in `settings.toml` applies at the next launch.
