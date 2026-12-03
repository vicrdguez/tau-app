"""Drive the desktop against a temporary server and check its rendered text and pixels."""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys

from attachment_journeys import folder, followup, review

binary, url, code, state = sys.argv[1:5]
scope = sys.argv[5:]
if scope not in ([], ["review"]):
    raise SystemExit("Expected an optional journey name: review")
state = Path(state)
out = Path("target/snaps")
out.mkdir(parents=True, exist_ok=True)
message = "tau UI real server proof"


def key(t, name, **mods):
    return {"t": t, "type": "key", "name": name, **mods}


def typing(t, text):
    return {"t": t, "type": "type", "text": text, "every": 0.001}


def check_picture(name, colors):
    pixels = subprocess.check_output([
        "magick", str(out / f"e2e-ui-{name}.png"), "-depth", "8", "rgb:-",
    ])
    for color in colors:
        if bytes.fromhex(color) * 8 not in pixels:
            raise SystemExit(f"{name}: rendered image is missing color #{color}")


def run(name, events, at, expected, *, picture=False, env=None):
    script = state / f"{name}.json"
    script.write_text(json.dumps([{"t": 0, "focus": True}, *events]))
    tree = out / f"e2e-ui-{name}.json"
    subprocess.run(
        [binary, "--live", "--realtime", "--script", str(script),
         "--snap", str(out / f"e2e-ui-{name}.png"), "--tree", str(tree),
         "--at", str(at), "--size", "1512x982", "--scale", "1"],
        check=True, timeout=at + 45, env=env,
    )
    data = json.loads(tree.read_text())
    texts = []

    def visit(value):
        if isinstance(value, dict):
            if isinstance(value.get("text"), str):
                texts.append(value["text"])
            for child in value.values():
                visit(child)
        elif isinstance(value, list):
            for child in value:
                visit(child)

    visit(data)
    for text in expected:
        if not any(text in actual for actual in texts):
            raise SystemExit(f"{name}: tree does not show {text!r}; inspect {tree}")
    if picture:
        check_picture(name, ("ff00ff", "00ff00") if picture is True else picture)
    print(f"e2e-ui {name}: passed", flush=True)


run("connect", [], 0.2, ["Connect"])
run("home", [
    key(0.2, "a", cmd=True), typing(0.3, url), key(0.4, "Tab"),
    typing(0.5, code), key(0.6, "Enter"),
], 3, ["Home", "ui → 127.0.0.1", "No projects yet"])

if scope == ["review"]:
    review(url, state, run, key, typing, os.environ.copy())
    sys.exit(0)

workdir = state / "project"
workdir.mkdir()
run("conversation", [
    key(0.8, "Escape"), typing(1, " cn"),
    key(1.3, "Enter", cmd=True),
    typing(1.5, "ui-proof"), key(1.7, "Tab"),
    typing(1.9, str(workdir)), key(2.1, "Tab"),
    key(2.3, "Enter"), typing(2.5, "y"),
    key(4, "w", alt=True), typing(4.2, "Faux echo"), key(4.4, "Enter"),
    typing(4.6, "high"), key(4.8, "Enter"),
    typing(5.0, message), key(5.2, "Enter", cmd=True),
], 10, [f"echo: {message}", "agent", "ui-proof"])

png = state / "clipboard.png"
subprocess.run(["magick", "-size", "96x48", "xc:#ff00ff", "-fill", "#00ff00",
                "-draw", "rectangle 48,0 95,47", f"PNG24:{png}"], check=True)
digest = hashlib.sha256(png.read_bytes()).hexdigest()[:16]

run("image-draft", [typing(1, "Compare these colors"), {"t": 1.5, "paste": {"png": str(png)}}],
    3, ["Compare these colors"], picture=True)
png.unlink()
reply = f"image digest {digest}"
run("image-sent", [key(1, "Enter", cmd=True)], 6, [reply, "agent"], picture=True)

pair = subprocess.check_output([os.environ["TAU_BIN"], "device", "pair", "reader"],
                               env={**os.environ, "HOME": str(state)}, text=True)
reader_code = next(line.removeprefix("Pairing code: ") for line in pair.splitlines()
                   if line.startswith("Pairing code: "))
reader = {**os.environ, "TAU_CLIENT_DIR": str(state / "reader"),
          "TAU_TOKEN_DIR": str(state / "reader-tokens")}
run("image-reopened", [
    key(0.2, "a", cmd=True), typing(0.3, url), key(0.4, "Tab"),
    typing(0.5, reader_code), key(0.6, "Enter"),
    key(3, "Escape"), typing(3.2, " oc"), key(4.2, "Enter"),
], 7, [reply, "agent"], env=reader, picture=True)

followup(url, state, run, key, typing)
folder(url, state, run, key, typing)
review(url, state, run, key, typing, reader)
