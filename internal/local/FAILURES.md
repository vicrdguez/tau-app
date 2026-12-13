# Local persistence failure catalogue

These cases belong to the storage seam. The app and client still need to test the UI and transport consequences.

| Failure | Storage check |
|---|---|
| Two spellings of the same address fork the profile, or a URL carries credentials, a query or a fragment | Canonical URL table; unsafe addresses are refused without echoing them |
| A URL path escapes its directory, or case-sensitive paths share a directory on macOS | Inspect the escaped server paths; reject links and non-regular files at managed paths |
| A new snapshot is public, or replacing a readable old file leaves it public | Check 0700 directories and 0600 config, settings and server snapshots |
| A restart changes the exact outbox bytes, or a rejected save replaces the previous snapshot | Reopen from disk; compare bytes including whitespace; refuse malformed bytes and a blocked destination |
| FC10 (storage only): without an override, credentials leak in a file or a storage error | Spy on the token adapter, scan all profile files after pairing and after adapter errors, and inject an adapter error containing the secret |
| Explicit `TAU_TOKEN_DIR` is ignored, consults the OS, or cannot restore a token after restart | Pair with only a token directory, reopen the profile, and check every token operation with an OS adapter spy |
| File tokens are public, cross server boundaries, or survive forget | Check token directory and file modes, pair distinct tokens for case-sensitive proxy paths, and check that forgetting one removes its file but not the other |
| An unsafe token directory silently falls back to the OS, or demo touches real storage | Point the override at a non-private directory and require pairing to fail without adapter calls; set both overrides to temporary paths and verify demo creates neither |
| FT13 (storage only): pins disappear, leak between servers, survive forget, or overwrite unreadable data | Round-trip the fixture's pins, reopen, switch servers, forget one, and try saving over malformed, wrong-shaped, unreadable and missing files |
| FM11 (storage only): removing an open item loses its drafts | Replace the workspace independently of the fixture's note and composer drafts, then reopen |
| Forget removes global settings or another server's files/token | Compare the other server and the global settings before and after forget, both on disk and in memory |
| Updating one TOML key drops comments, unknown values, or a user's later hand edit | Compare exact unrelated source and read the edited values back; exercise quoted keys, dotted assignments and inline tables |
| Invalid or unreadable TOML is treated as empty and overwritten | Refuse malformed and blocked config/settings files; do not touch the token adapter on invalid config |
| Key override diagnostics point to reserialized TOML rather than the user's lines | Read the exact settings bytes alongside the decoded values, including comments and line endings; keep the bytes but no values on a syntax error |
| Demo behaves differently from live storage, or shares mutable snapshots | Exercise common profile, settings, and document round trips against both; mutate input and output byte slices |

FT13 copy, FM11's `x`/`:q` handling and FC10's HTTP confirmation, logging and UI are not covered here.
