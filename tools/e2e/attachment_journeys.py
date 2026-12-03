"""Acceptance checks using independent desktop clients, the host, and the test provider."""

import base64
from hashlib import sha256
import json
import os
import subprocess
import time
from urllib.error import HTTPError
from urllib.request import Request, urlopen


def call(url, name, **body):
    request = Request(f"{url}/v1/{name}", data=json.dumps(body).encode(), headers={
        "Content-Type": "application/json", "Authorization": f"Bearer {os.environ['TAU_TOKEN']}",
    })
    with urlopen(request, timeout=20) as reply:
        return json.load(reply)["result"]


def followup(url, state, run, key, typing):
    png = state / "large.png"
    subprocess.run(["magick", "-seed", "34", "-size", "960x720", "xc:gray", "+noise", "Random",
                    "-depth", "8", "-fill", "#ff00ff", "-draw", "rectangle 0,0 479,95",
                    "-fill", "#00ff00", "-draw", "rectangle 480,0 959,95", f"PNG24:{png}"], check=True)
    data = png.read_bytes()
    assert len(data) > 1024 * 1024, "fixture must exceed the ordinary HTTP body limit before encoding"
    digest = sha256(data).hexdigest()
    project = "ui-proof"

    def conversations():
        return {c["conversation"] for c in call(url, "conversations", project=project)["items"]}

    before = conversations()
    run("image-followup", [key(0.8, "Escape"), typing(1, " oc"), key(2, "Enter"),
                           typing(2.5, "i"), typing(2.8, "Look at the new screenshot"),
                           {"t": 3.2, "paste": {"png": str(png)}}, key(4.5, "Enter", cmd=True)],
        9, [f"image digest {digest[:16]}"], picture=True)
    assert before == conversations(), "a follow-up created a new conversation"
    chat = max(before)
    entries = call(url, "history", project=project, conversation=chat)["items"]
    assert sum(block.get("data") == base64.b64encode(data).decode() for entry in entries
               if entry["kind"] == "pi.user" for message in entry.get("model", [])
               if isinstance(message["content"], list) for block in message["content"]) == 1
    stored = call(url, "getAttachment", project=project, id=digest + ".png")
    assert base64.b64decode(stored["data"], validate=True) == data


def click(t, target):
    return {"t": t, "type": "click", "key": target}


def folder(url, state, run, key, typing):
    project = "ui-proof"
    root = state / "outside-project"
    (root / "nested").mkdir(parents=True)
    files = {"keep.txt": "sienna-frozen-735", "nested/keep.txt": "indigo-frozen-624",
             "omit.txt": "must-not-be-shared-493"}
    for name, content in files.items():
        (root / name).write_text(content)
    run("folder-selected", [typing(0.9, "Compare the selected files"), click(1.3, "attach-folder"),
                            {"t": 1.7, "type": "file-dialog", "path": str(root)},
                            click(2.5, "attach-toggle-omit.txt"), click(3, "attach-confirm")],
        4, ["keep.txt", "nested/keep.txt"])
    for name, content in files.items():
        assert not (state / ".tau" / "projects" / project / "attachments" /
                    (sha256(content.encode()).hexdigest() + ".txt")).exists(), "sent before confirmation"
        (root / name).unlink()
    run("folder-sent", [key(1, "Enter", cmd=True)], 6, [files["keep.txt"], files["nested/keep.txt"]])
    chat = max(c["conversation"] for c in call(url, "conversations", project=project)["items"])
    history = call(url, "history", project=project, conversation=chat)["items"]
    received = json.dumps([e["model"] for e in history if e["kind"] == "pi.user"])
    assert "nested/keep.txt" in received and files["omit.txt"] not in received
    omitted = sha256(files["omit.txt"].encode()).hexdigest() + ".txt"
    assert not (state / ".tau" / "projects" / project / "attachments" / omitted).exists()
    for name in ("keep.txt", "nested/keep.txt"):
        data = files[name].encode()
        obj = call(url, "getAttachment", project=project, id=sha256(data).hexdigest() + ".txt")
        assert base64.b64decode(obj["data"], validate=True) == data


def review(url, state, run, key, typing, reader):
    project = "review-proof"
    work = state / "review-workdir"
    work.mkdir()
    figure = work / "mockup.png"
    note = state / "observation.png"

    def picture(path, first, second):
        subprocess.run(["magick", "-size", "96x48", f"xc:{first}", "-fill", second,
                        "-draw", "rectangle 48,0 95,47", f"PNG24:{path}"], check=True)
        return path.read_bytes()

    original = picture(figure, "#ff00ff", "#00ff00")
    observation = picture(note, "#00ffff", "#ff0000")
    call(url, "bind", project=project, workdir=str(work), extensions=["w1"])
    call(url, "setOptions", project=project, extension="w1", patch={
        role: "faux/echo" for role in ("designer", "implementer", "reviewer")})
    chat = call(url, "create", project=project, workflow="w1")["conversation"]

    def publish(text, **extra):
        return {"tool": "publish_design", "arguments": {"text": text,
                "figures": [{"path": figure.name, "alt": "Toolbar mockup"}], **extra}}

    def read_revision(number):
        deadline = time.monotonic() + 10
        while True:
            try:
                return call(url, "decision", project=project, decision=f"w1:{chat}:design#{number}")
            except HTTPError as e:
                if (json.load(e).get("refused", {}).get("code") != "unknown_decision"
                        or time.monotonic() >= deadline):
                    raise
                time.sleep(0.1)

    script = state / "faux-script.json"
    script.write_text(json.dumps([publish("Compare the proposed toolbar.\n\n{{figure:1}}\n\nEnd of proposal.")]))
    call(url, "input", project=project, conversation=chat, text="Make a mockup.", requestId="publish-1")
    first = read_revision(1)
    first_id = sha256(original).hexdigest() + ".png"
    assert first["decision"]["annotationImages"]
    assert (first["text"].index("proposed toolbar.") < first["text"].index(f"attachment:{first_id}")
            < first["text"].index("End of proposal."))
    revised = picture(figure, "#ff00ff", "#0000ff")
    open_decision = [key(0.8, "Escape"), typing(1, " n")]
    run("review-original", open_decision, 3, ["Compare the proposed toolbar."], picture=True)
    run("review-full-size", [*open_decision, click(2.2, f"decision-figure-{first_id}")],
        3, ["96 × 48 pixels"], env=reader, picture=True)
    note_text = "The actual toolbar clips here."
    run("review-note-cancel", [*open_decision, click(2.2, f"decision-figure-{first_id}"),
                                key(2.6, "Escape"), typing(3.1, " mn"), typing(3.6, note_text),
                                {"t": 4.0, "paste": {"png": str(note)}}, key(4.5, "Escape"),
                                key(4.8, "Escape"), typing(5.2, " ad"), key(6, "Escape")],
        7, [note_text], env=reader, picture=("00ffff", "ff0000", "ff00ff", "00ff00"))
    assert read_revision(1)["decision"]["status"] == "open"
    note.unlink()
    step = publish("Compare the revised toolbar.", replies=[{"annotation": 0, "text": "Fixed."}])
    step["expectImage"] = sha256(observation).hexdigest()
    script.write_text(json.dumps([step]))
    run("review-note-sent", [*open_decision, typing(2.2, " ad"), typing(2.8, "2"), typing(3.5, "y")],
        6, ["answered revise", note_text], env=reader)
    second = read_revision(2)
    figure.unlink()
    old = read_revision(1)
    assert old["text"] == first["text"] and old["decision"]["status"] == "answered"
    [annotation] = old["decision"]["annotations"]
    assert annotation["text"] == note_text and annotation["range"]["end"] > annotation["range"]["start"]
    [ref] = annotation["attachments"]
    assert ref["id"] == sha256(observation).hexdigest() + ".png"
    new_id = sha256(revised).hexdigest() + ".png"
    assert new_id != first_id and f"attachment:{new_id}" in second["text"]
    run("review-revision", open_decision, 3, ["Compare the revised toolbar."], picture=("ff00ff", "0000ff"))
    run("review-history", [*open_decision, typing(2.1, "za"), click(2.6, "open-revision-1")],
        4, ["answered revise", note_text],
        picture=("ff00ff", "00ff00", "00ffff", "ff0000"))
    for id_, data in [(first_id, original), (new_id, revised), (ref["id"], observation)]:
        got = call(url, "getAttachment", project=project, id=id_)
        assert base64.b64decode(got["data"], validate=True) == data
