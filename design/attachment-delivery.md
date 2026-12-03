# Attachment delivery contract

The desktop and host changes live on `feat/review-attachments` in their respective repositories. The existing small inline PNG remains compatible. New clients discover `putAttachment` and `getAttachment` in the handshake before using snapshot references.

## Transfer

`putAttachment {project,mimeType,data}` accepts canonical base64 on an authenticated call and returns `{id}`. Only this call has a 24 MiB JSON limit. Limit raw files to 16 MiB. `getAttachment {project,id}` returns `{mimeType,data}` from that project only. IDs are lowercase SHA-256 hex plus `.png`, `.txt`, or `.bin`, corresponding to static PNG, UTF-8 text, and other bytes. Never interpret a display name as a host path. Ordinary calls keep the 1 MiB limit.

`input.attachments` and `annotations[].attachments` contain ordered `{id,name}` references. Cap a submission at 128 files and 16 MiB total. Upload on submission, not selection. A retry uses the same bytes, references, and request ID. Keep the device draft or outbox copy until acknowledged. A document refers to a captured image with `![alt](attachment:<id>)`. Fetch only that scheme from the current project. A decision advertises `annotationImages: true` only when its workflow accepts image feedback.

## Required evidence

- Submit a valid PNG larger than 1 MiB to an existing chat. Check the exact bytes at the provider and the unchanged conversation ID.
- Select only some files from a client folder, change the originals, and verify the submitted snapshots and relative names. No unselected file is sent.
- Publish two workflow document revisions, change or remove the source figure, and reopen each revision at its original image. A missing figure blocks publication.
- Attach a screenshot to one passage note. Cancel readback, reopen, confirm, then verify the same note and image on a second device and in the receiving workflow's model input.
