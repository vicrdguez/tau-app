<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/svg/tau-wordmark-on-dark.svg">
    <source media="(prefers-color-scheme: light)" srcset="brand/svg/tau-wordmark-on-light.svg">
    <img alt="tau" src="brand/svg/tau-wordmark-on-light.svg" height="72">
  </picture>
</p>

<p align="center">
  The desktop app for <a href="https://github.com/vicrdguez/tau">tau</a>: a native, keyboard-first window onto one tau server.
</p>

<p align="center">
  Built in Go with <a href="https://github.com/egoist/mygo">mygo</a> · <a href="#install-tau">Install Tau</a> · Develop with Nix
</p>

---

The app shows what needs you (open decisions), what broke (failed runs and faulted tasks), what runs (conversations) and what happened (events), across every project on the server. It knows no workflow of its own: it is complete for the bare agent and shows any workflow through the core's own shapes. Keys follow nvim and Doom Emacs habits: modes, a leader with which-key, the `:` line and pickers rising from the bottom.

## Install Tau

Get Tau from [GitHub Releases](https://github.com/vicrdguez/tau-app/releases). Choose **Latest** for Stable. If there is no stable release yet, wait for it or deliberately choose a **Pre-release** to try Beta. You don't need Nix for these downloads.

- **Apple Silicon Mac:** Open `tau-app-VERSION-arm64.dmg`, drag Tau into Applications (or your own `~/Applications`), and open the installed copy, not the one on the disk image.
- **Linux:** Download `tau-app-VERSION-linux-amd64.tar.gz` for x86-64 or `tau-app-VERSION-linux-arm64.tar.gz` for ARM64. Extract it into a dedicated, writable directory, such as `~/.local/tau-app`. Keep the bundled fonts and icons beside the executable. From that directory run `./tau-app` (or `./tau-app --demo` to try it offline). Don't extract it into a shared bin directory: the updater manages files in the install directory.
  Use a graphical session with GTK 4.14 or newer, libsecret, Vulkan, and working graphics drivers. On Ubuntu 24.04 the release smoke uses `libgtk-4-1 libsecret-1-0 libvulkan1 libgl1-mesa-dri`. Use a desktop keyring that provides Secret Service for pairing.
- **Android:** Follow [Install and update on Android](mobile/README.md#install-and-update).

### Update desktop Tau

1. Open **Settings** with `⌘,`, `Space h s`, or `:settings`, even from **Connect**. Filter for **Updates** to see the installed version and channel.
2. Choose **Check now** to look for a release. If one is offered, choose **Install update**. Tau verifies the signed download.
3. When installation finishes, choose **Relaunch** to start the new version. Tau does not install or relaunch automatically.

If Tau can't write to its install location, install a fresh download in a writable location. Update Nix-managed copies through Nix instead. Demo and development builds do not check for releases.

### Choose a release channel

**Stable** is the default, even if you installed a beta by hand. Before the first stable release, the desktop Stable check reports a failure because GitHub has no Latest update manifest. Tau does not switch you to Beta. Select **Beta** in Updates to get newer prereleases as well as newer stable releases. Switching back to Stable waits for a newer stable release; it never downgrades Tau.

The channel and **Automatic checks** are saved on this device, not on the paired server. Release builds check GitHub directly on launch and about every six hours while in use, unless you turn automatic checks off. Android also checks when it returns to the foreground. **Check now** still works with automatic checks off. Checks send no Tau credentials, server addresses, or conversation content.

Release maintainers: see the [activation and recovery runbook](tools/release/README.md).

## Themes

**`tau-ink`** is the default dark palette. **`tau-paper`** is its light companion. All five palettes share one desktop layout: thin dividers, a foldable project tree, and Iosevka Aile for the interface and prose. Code, shortcuts, IDs, and fixed numeric columns use monospaced Iosevka. [Sanrok Studio](https://sanrok.studio/) inspired the Ink and Paper palettes and the tree layout.

| `tau-ink` | `tau-paper` |
| --- | --- |
| ![Home in tau-ink](internal/app/testdata/golden/1280x800/home-tau-ink.png) | ![Home in tau-paper](internal/app/testdata/golden/1280x800/home-tau-paper.png) |

The header sun or moon shows the target appearance. It switches Ink and Paper in either direction, takes Ember or Ember Soft to Ember Light, and takes Ember Light back to Ember. [Settings](#local-settings) offers all five palettes, including the three [Ember](https://github.com/ember-theme) variants. See the [visual language guide](design/reference/visual-language.md) for the shared layout.

<details>
<summary>More demo screens in Ember</summary>

<table>
  <tr>
    <td width="50%"><img alt="The start page" src="internal/app/testdata/golden/1280x800/start.png"></td>
    <td width="50%"><img alt="Home: what needs you, what failed, what runs and what happened" src="internal/app/testdata/golden/1280x800/home.png"></td>
  </tr>
  <tr>
    <td align="center"><sub>The start page</sub></td>
    <td align="center"><sub>Home</sub></td>
  </tr>
  <tr>
    <td width="50%"><img alt="A conversation with a run in progress" src="internal/app/testdata/golden/1280x800/conversation-streaming.png"></td>
    <td width="50%"><img alt="Answering a decision through the readback" src="internal/app/testdata/golden/1280x800/readback-answer.png"></td>
  </tr>
  <tr>
    <td align="center"><sub>A conversation, mid-run</sub></td>
    <td align="center"><sub>Answering a decision</sub></td>
  </tr>
</table>

</details>

## What is here

| Folder | What it holds |
|---|---|
| [`cmd/tau/`](cmd/tau/) | Desktop entry point. |
| [`mobile/`](mobile/README.md) | Android app, phone-sized desktop Demo and device smoke steps. |
| [`internal/app/`](internal/app/) | Native screens, commands, theme and screenshot tests. |
| [`internal/client/`](internal/client/) | Pairing, HTTP, event streams, [writes and readback](internal/client/write_runtime.md), and Demo. |
| [`internal/local/`](internal/local/) | Device profile, settings, drafts and per-server state. |
| [`internal/`](internal/) | Also contains the keymap, modal editing and Markdown preparation packages. |
| [`e2e/`](e2e/README.md) | Desktop and server acceptance tests. |
| [`nix/`](nix/README.md) | Release packaging, assets, checks, and checkout commands. |
| [`design/`](design/README.md) | The design package: the spec, the connection rules, the keymap and its grammar, the visual language and tokens, test data in the protocol's shapes, the failure catalogue, mockups and wireframes. **Start here.** |
| [`brand/`](brand/README.md) | The tau logo: mark, wordmark and app icons, as SVG and PNG, in each colour version. |
| [`tools/proto/`](tools/proto/README.md) | An HTML prototype that renders every state of the design and checks it against the design's rules, plus the keymap lint. |

## The server

The app talks to a [tau](https://github.com/vicrdguez/tau) server over HTTP and server-sent events. tau's own docs define the protocol. Where this repository and tau disagree, tau wins.

## Share a file or screenshot

In a new or continuing chat, paste a screenshot or use the file or folder control. For a folder, review the relative filenames and confirm the selection. Tau copies those files into the draft. You can remove a copy without touching the original. Send the message to share the copies with the host. Sending a follow-up does not create another chat.

A host that supports snapshot uploads accepts up to 128 files and 16 MiB of original bytes in one submission. Only the upload has a larger request budget. The model receives the contents of text files and, if it accepts images, the pixels of static PNGs. Other binary files have a snapshot location on the host; interpreting them requires suitable tools. Selecting a folder does not give the host access to the device.

In a workflow review, open a published figure to inspect it. When the workflow accepts image feedback, paste a screenshot into a passage note. Review the note and its image together before confirming the answer. W1 design reviews use this path. Ordinary Markdown image URLs do not load automatically.

Unsent drafts stay on this device. Published snapshots stay with the project's history, outside its working repository, and have no time-based expiry. See [storage and retention](design/attachments.md) and the [transfer contract](design/attachment-delivery.md).

## Build and run

Run these commands from the checkout with Nix flakes enabled. Start with `nix run .#demo` to try the app without a server or a saved profile.

| Command | Result |
|---|---|
| `nix run` | Open tau. Connect appears if no server is paired. |
| `nix run .#demo` | Open the offline demo with an in-memory profile. |
| `nix run .#dev` | Run the working tree. Add `-- --demo` for fixture data. |
| `nix build` | Build the desktop executable at `result/bin/tau`. |
| `nix build .#app` | On macOS, build `result/Applications/tau.app`. The bundle depends on its Nix store closure. |
| `nix develop` | Enter the development shell with Go and the packaged assets. |
| `nix run .#test` | Check Go formatting, run vet and test the module. |
| `nix flake check` | Run the isolated checks on tracked source. Stage new files first. |
| `nix run .#e2e` | Run the [acceptance journeys](e2e/README.md) with a temporary server and native windows. |

Both the desktop client and the server have an executable named `tau`. Use `nix run` here to launch the desktop client without changing which command your shell uses for the server.

To compare the native scenes with the checked-in screenshots, run this in `nix develop`:

```sh
out=$(mktemp -d)
echo "$out"
go test ./internal/app -count=1 \
  -run '^TestNativeScenes$|^TestNativeHomeCache$|^TestNativeOrdinaryFence$' \
  -args -visual -visual-out "$out"
```

## Local settings

The app stores `client.toml`, `settings.toml` and per-server state under `~/.config/tau`. Device tokens use the system secret store, with the service name `tau <server URL>`. Demo does not read or modify this profile.

Open Settings with `␣hs`, `:settings` or `⌘,`. The theme row and `␣ht` (`:theme`) cycle through `tau-ink`, `tau-paper`, `ember`, `ember-soft`, and `ember-light` in that order. The header switch and the cycle commands apply the palette and save it immediately. If saving fails, the palette stays active until you quit and the app reports that it was not saved. If you edit `settings.toml` by hand, restart the app to load it. The legacy values `ink` and `paper` still work.

```toml
theme = "tau-ink"
reading_width = 840
motion = true
```

- `TAU_CLIENT_DIR` overrides the profile directory.
- `TAU_TOKEN_DIR` explicitly selects a private directory for token files instead of the system secret store.
- `TAU_ASSETS` overrides the packaged fonts and icons.
