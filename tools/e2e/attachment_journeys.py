"""Acceptance checks using independent desktop clients, the host, and the test provider."""

import base64
from hashlib import sha256
import json
import os
from pathlib import Path
import subprocess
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
