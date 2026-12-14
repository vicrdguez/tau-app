# File snapshots in chats and reviews

A chat attachment captures what a person shared. A published figure captures what a workflow asked someone to review. Neither requires the reviewer to copy a file into the selected project's repository.

## A copy, not access to a device

An attachment is a snapshot of selected bytes. Editing or deleting the original does not change the snapshot. Selecting a client file does not grant the host access to its parent directory. For a folder, the picker shows the files to include before copying anything. It does not mount or sync the folder.

A host path in a prompt means something different. The agent may use its existing tools to read that location at the time of the request. Naming a path does not attach its contents or expand the role's permissions. The conversation still belongs to the selected project. A host path picker is not required to support snapshots.

## Where the copy lives

- **Unsent draft.** The desktop keeps a private copy with the draft on this device. Removing the attachment or discarding the draft releases that copy. A send that fails must leave the bytes available for recovery. An unknown outcome must not trigger creation of a second conversation.
- **Sent chat or answer.** The host owns the snapshot under `~/.tau/projects/<project>/attachments/`, beside `store.sqlite`, not in the working repository. A backup or restore must cover both. Devices paired to the host can read the snapshot with the record. The client may release its draft copy once the host confirms the input or answer. An acknowledged `create` alone is not confirmation of the first input.
- **Published document.** The workflow captures each image when it publishes a revision. If capture fails, the workflow must not present the incomplete revision for approval. A replacement revision can use a new snapshot. The old revision keeps the one the reviewer saw. A generated file the workflow never publishes remains its own working file.

Published snapshots have no time-based expiry. Keep them while their records remain in project history, even after an answer or a finished run. No automatic deletion of source files or old reviews. A size refusal leaves the draft intact rather than making space by evicting older images. Published records and their backups may contain sensitive material.

## Three places for an image

**In a chat**, paste a screenshot into the composer. It appears before send and can be removed without deleting the prompt. The transcript shows the sent image rather than just its media type. A model that accepts images receives the pixels. Do not send the text alone if the server or model cannot accept the attachment.

**In a workflow document**, the workflow places the captured image inline with its alt text. An image reference names a snapshot in that project's published revision. An ordinary remote URL or local Markdown path does not cause a fetch. In a [desktop passage preview](spec.md#published-review-comparison), resolve figures against the displayed version's original source and project, never the latest or a working file. The existing frameless viewer opens that snapshot. Close it with its Close control or Esc to restore focus to the same passage and version. The viewer gets Esc before the reader. A note on a current figure uses its place in the current document, not coordinates in the image.

**In a review note**, the screenshot belongs to that particular note. It stays in the local draft until the reviewer sends the answer. The readback shows which notes carry images. Reopening an answered decision shows the images with the same notes. A workflow that uses those notes for model feedback must forward the images with their text, or tell the reviewer that it cannot do so.

## Delivery and evidence

1. **One PNG in a new bare chat.** Paste the image into the composer. The client sends `create` then `input`. Keep text-only input compatible. An inline PNG must fit the 1 MiB JSON request budget, including the prompt and base64 encoding. Refuse an oversized inline PNG before creating a conversation. Verify with two independently paired clients: paste into the first, compare the bytes seen by the model with the pasted PNG, then render the saved pixels on the second without the source file.
2. **Images published with a review.** Publish a mockup, replace its source, and publish a revision. Reopen both after the worktree is gone. Each shows its own image. With [qualified review evidence](client.md#published-review-evidence), inspect the earlier figure from the passage preview and close the viewer. The preview stays on the earlier passage. A missing source at publication must not produce a decision with a broken figure.
3. **Images sent with review notes.** Attach a different screenshot to one passage, cancel readback, reopen, and submit. Verify the right note keeps the image and the receiving workflow gets those bytes. An answer retry must not create another attachment or move the image to a different note.

The [snapshot delivery contract](attachment-delivery.md) extends the original inline transport with file and folder selection, continuing chats, and separate uploads. Live client filesystem access, a second working directory, and drawing on screenshots are outside this design.
