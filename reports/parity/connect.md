# Connect copy, credential fields, and pending status · #164 / #188

Connect is not among the 18 pinned Rust scenes. The original audit compared Go `bf0280b` with Rust `c9a943f` (`crates/tau-app/src/copy/connect.rs`, `crates/tau-app/src/screens/connect/tests.rs`). The Go repairs are in `421b50e` (#164) and `08d2f9f` (#188).

| Audit finding | Current Go behavior |
|---|---|
| Code cleared before refusal | A code refusal is shown below the masked field while it holds the attempted code. Editing the tried field hides the stale error; a late reply preserves edits and focus. Clearing the code drops undo, redo, and the modal register. The code is not exposed in accessibility or copied out. |
| Standard code and Host refusals lost their reason | Shows recognized reasons, including `The pairing code is wrong or expired.` and the Host/Origin sentence with the `--allow-host` guidance. Known form refusals can show `Not done: …`; arbitrary/reflected server text stays out of the UI. |
| Unreachable omitted address and OS cause | Shows a safe canonical origin and a known typed network cause when available. Proxy paths, raw transport and storage errors, and other potentially private or arbitrary strings remain redacted. |
| Protocol mismatch omitted peer version | Shows a bounded numeric peer version when known. Missing and invalid headers get separate messages without echoing the header. |
| Lost reply used generic copy | Says `No reply from the server.` and warns that the chosen name may already be used and this device has no saved token. Advises pairing under a new name and revoking the old one. It never resends automatically. This is distinct from a definite refusal. |
| A second fresh submit left the footer saying `pairing…` after completion | The reactive form row is the sole pending status. A second fresh submit does not send another request. A refusal replaces the pending status with the final error and restores the connect control without clearing newer footer feedback or moving focus. |

**Verification:** The mounted Root checks use real loopback Pair requests for known and hostile replies, lost vs. refused outcomes, and a held refusal with two fresh Enter presses. FC10 covers fresh `y`, repeat rejection, and masking on plain HTTP. FC13 and the focused privacy checks cover safe failure placement, field edits, and credential canaries. The #188 test failed before the fix with the connect control re-enabled but `pairing…` still shown. These checks and `nix run .#go-test` passed on `08d2f9f` and on its clean merge tree with verified `0671709` and corrected workspace `b76bf8b`. The earlier #164 native loopback privacy smoke passed on `421b50e` merged with `18a38b8`, using an isolated token adapter, not the OS Keychain.
