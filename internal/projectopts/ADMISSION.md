# Project options

This package owns field display and search safety, editor preparation and input parsing, device draft encoding, and the revision evidence for per-extension option patches. It may import the standard library, `internal/client` for model and write types, and `internal/content` for safe text.

The desktop shell owns native controls, command authority, refresh and acquisition, the device storage handle, and when to send or retry writes. The client owns wire validation, writes, the outbox, and publishing server replies. This package takes their data as input; it performs no I/O.
