# Home cache controls · pre-Review-6 renderer

These are the original 1× Tester frames, not updated goldens. Warm means the same six real Peek visits as the canonical Conversations comparison, then return to Home. It does not mean seeding model labels or replacing the canonical first-inbox Home capture. The later frame has different inbox rows because Demo really advanced.

| Width | Warm before #183 (with #177) | Warm after #183 | Cold after #183 |
|---|---|---|---|
| 1280 | [home-warm.png](before/1280x800/home-warm.png) | [home-warm.png](after/1280x800/home-warm.png) | [home-cold.png](after/1280x800/home-cold.png) |
| 999 | Byte-identical to the after frame | [home-warm.png](after/999x800/home-warm.png) | [home-cold.png](after/999x800/home-cold.png) |
| 720 | Byte-identical to the after frame | [home-warm.png](after/720x800/home-warm.png) | [home-cold.png](after/720x800/home-cold.png) |

The before source was `743c2f2402adc41ed52266a2637fdb15c14867a2` (tree `af1930bdebb3d72264361e1edca23daaa10b0e1f`), with `95aced3`; after was `e9cd4cae2f30fa4cb6a82cebe3072edddfb941cb` (tree `1b056b8affa70d419280123dd038a2ca0d75fb2e`), merging actual `dba33c5`. The same `TestNativeHomeCache` passed at all three widths on both. The sources differ by the #183 provider; neither uses the final renderer. Compare to the actual warmed Rust `<size>/home.png` on `c9a943f` using the [pinned rerender](../README.md#reproduce-the-archived-sheet-from-a-clean-checkout). Rust's selected decision #2 is the same as Go's cold capture, not Go's warmed Peek.

At 1280, #177 already reclaimed the wide facts and removed the misleading individual model from the whole-change head. #183 uses some label width for the previously absent workflow column without erasing actual facts. The four Failed rows still have the same projects and IDs (`render-core #6`, `notes-cli #5`, `render-core #5`, `forecasts #2`), fault/run reasons and known times (`14:10`, `Nov 12 08:03`); the two unknown times stay blank. `w1`/`w2` show only where known. The dependency remains in the row's full description; don't infer that all of it is visible in the 536-DIP list. Rust overlaps its `after …` suffix with the row at that width; Go doesn't copy the overlap. The Running rows keep #4 Sonnet and indented #7 Opus, with blank times, project/ID, complete `Export the event log · whole change`, and `1 of 3 running`. #3 has no individual model on the head. The 720/999 cold frames are also byte-identical before/after #183. The preset names and added change group are earlier approved Go differences.

To capture fresh controls on the integrated source, use the [explicit visual command](../README.md#verify-a-new-integrated-go-source). `index.html` puts the new `home-warm.png` next to its Rust Home reference. The log includes mounted text/labels; the PNGs, not the text dump, show ellipsis and clipping.
