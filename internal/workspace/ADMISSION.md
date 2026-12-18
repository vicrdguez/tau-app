# Workspace

Workspace owns open-item identity and order, the Open tree and folds, remembered cursors and labels, jump history, and the workspace and jump document codecs. It may import the standard library and `internal/client`, `internal/conversations`, and `internal/metrics` directly. Chart keys are opaque here; metrics owns their interpretation.

The desktop supplies a comparable cursor type and maps routes to native stops. It owns landing and focus, the sidebar width default and clamp, and device I/O, including when to save and how to report a failed write. Chart Back can visit a board stop without saving; normal Back and Forward save after a successful landing.
