#!/usr/bin/env python3
"""Build the #15 review sheet from real 1x PNGs; never renders a substitute."""

import argparse
import hashlib
import html
import json
from pathlib import Path
import shutil
import struct


ROOT = Path(__file__).resolve().parents[2]
WIDTHS = (1280, 999, 720)
MATRIX = ROOT / "reports/parity/scenes.json"
CONTROLS = {
    "home": {
        "home-cold": "Go Home before visiting the six recorded conversation streams",
        "home-warm": "Go Home after six real Peek visits and the later inbox frame",
    },
    "conversations": {
        "conversations-cold": "Go Conversations before visiting the other recorded Peek streams",
    },
}


def check_png(path, width):
    data = path.read_bytes()
    if len(data) < 33 or data[:16] != b"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR":
        raise ValueError(f"not a PNG: {path}")
    size = struct.unpack_from(">II", data, 16)
    if size != (width, 800):
        raise ValueError(f"{path}: got {size}, expected {width}×800")
    return hashlib.sha256(data).hexdigest()


def artifact(path, out, bucket, width, optional=False):
    if optional and not path.is_file():
        return None
    digest = check_png(path, width)
    rel = Path(bucket) / f"{width}x800" / path.name
    dest = out / rel
    dest.parent.mkdir(parents=True, exist_ok=True)
    shutil.copyfile(path, dest)
    return {"path": rel.as_posix(), "sha256": digest, "width": width, "height": 800}


def sheet(index):
    e = html.escape
    rows, links = [], []
    for row in index["captures"]:
        ident = f'{row["scene"]}-{row["width"]}'
        links.append(f'<a href="#{ident}">{e(ident)}</a>')
        cells = []
        for side, label in (("rust", "Rust reference"), ("go", "Go native")):
            value = row[side]
            caption = label if side == "go" else f'{label}: {row["mapping"]}'
            if not value:
                picture = '<p class="missing">No suitable image</p>'
            else:
                path = e(value["path"])
                if side == "go" and row["status"] == "rejected":
                    caption += " (rejected diagnostic, not a golden)"
                picture = f'<a href="{path}"><img loading="lazy" src="{path}" alt="{e(caption)}"></a>'
                caption = f'{e(caption)} · <code>{path}</code>'
            cells.append(f"<figure><figcaption>{caption}</figcaption>{picture}</figure>")
        controls = []
        for sample in row.get("controls", []):
            path = e(sample["path"])
            caption = e(sample["caption"])
            if sample["status"] == "rejected":
                caption += " (rejected diagnostic)"
            compare = ""
            if sample["name"] == "home-warm":
                ref = e(row["rust"]["path"])
                compare = f'<a href="{ref}"><img loading="lazy" src="{ref}" alt="Warmed Rust Home"></a>'
            controls.append(f'<details><summary>{caption} · <code>{path}</code></summary>'
                            f'<div class="pair">{compare}<a href="{path}">'
                            f'<img loading="lazy" src="{path}" alt="{caption}"></a></div></details>')
        rows.append(f'<section id="{ident}"><h2>{e(ident)} · {row["variant"]} · {row["status"]}</h2>'
                    f'<p>{e(row["notes"])}</p><div class="pair">{"".join(cells)}</div>{"".join(controls)}</section>')
    return f"""<!doctype html><html lang="en"><meta charset="utf-8">
<title>Tau #15 · native scene review</title>
<style>
body{{font:16px system-ui; margin:22px; background:#f6f3ed; color:#221d16}}
h1,h2,p{{margin:.5rem 0}} nav{{display:flex;flex-wrap:wrap;gap:8px 16px}}
section{{margin-top:2rem;border-top:1px solid #afa89b;padding-top:12px}}
.pair{{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:16px}}
figure{{margin:0;min-width:0}} img{{width:100%;height:auto;display:block}}
figcaption{{margin-bottom:6px;font-weight:600}} .missing{{padding:1em;background:#ece5d8}}
</style>
<h1>Tau #15 · native scene review</h1>
<p>Go source: <code>{e(index['go_source'])}</code> · Rust reference source: <code>{e(index['rust_source'])}</code>.</p>
<p>Click either frame for the original pixels. Diagnostic, missing and unreviewed frames are not parity passes. This sheet does not score pixel differences.</p>
<p><a href="index.json">Machine-readable index and PNG hashes</a></p><nav>{' '.join(links)}</nav>
{''.join(rows)}</html>
"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--rust", required=True, type=Path, help="Rust reference/ with all three width directories")
    parser.add_argument("--go", required=True, type=Path, help="Go golden/ or fresh -visual-out directory")
    parser.add_argument("--go-source", required=True, help="exact cumulative source revision used for capture")
    parser.add_argument("--out", required=True, type=Path, help="new directory for self-contained sheet and PNGs")
    parser.add_argument("--allow-incomplete", action="store_true", help="include missing/rejected rows; diagnostic only")
    parser.add_argument("--require-ordinary-fence", action="store_true",
                        help="require the Review 8 720 DIP native fence probe, including when it is missing")
    args = parser.parse_args()
    manifest = json.loads(MATRIX.read_text())
    for file, expected in manifest["shared_sha256"].items():
        actual = hashlib.sha256((ROOT / file).read_bytes()).hexdigest()
        if expected != actual:
            parser.error(f"shared input version differs: {file}; regenerate matching Rust references")
    pins = {}
    for line in MATRIX.with_name("rust-references.sha256").read_text().splitlines():
        digest, rel = line.split()
        pins[rel] = digest
    def scene_widths(scene):
        return scene.get("widths", WIDTHS)

    expected = {f"{w}x800/{scene['rust']}.png" for scene in manifest["scenes"]
                for w in scene_widths(scene) if scene["rust"]}
    if set(pins) != expected:
        parser.error("scene map must cover precisely the 54 pinned Rust references")
    for rel, digest in pins.items():
        if hashlib.sha256((args.rust / rel).read_bytes()).hexdigest() != digest:
            parser.error(f"Rust reference byte hash differs: {rel}")
    present_go = {p.relative_to(args.go).as_posix().removeprefix("rejected/") for p in args.go.rglob("*.png")}
    scenes = [scene for scene in manifest["scenes"] if scene["go"] != "ordinary-fence"
              or args.require_ordinary_fence or "720x800/ordinary-fence.png" in present_go]
    wanted_go = {f"{w}x800/{scene['go']}.png" for scene in scenes for w in scene_widths(scene)}
    families = [{f"controls/{w}x800/{name}.png" for w in WIDTHS for name in scenes} for scenes in CONTROLS.values()]
    wanted_controls = set().union(*families)
    if unexpected := present_go - wanted_go - wanted_controls:
        parser.error(f"unmapped Go captures: {', '.join(sorted(unexpected))}")
    for family in families:
        if present_go & family and (missing := family - present_go) and not args.allow_incomplete:
            parser.error(f"incomplete cache controls: {', '.join(sorted(missing))}")
    args.out.mkdir(parents=True, exist_ok=False)
    index = {"go_source": args.go_source, "rust_source": manifest["rust_source"],
             "shared_sha256": manifest["shared_sha256"], "captures": []}
    unavailable = []
    for scene in scenes:
        for w in scene_widths(scene):
            size = f"{w}x800"
            name = scene["go"]
            rust_name = scene["rust"]
            ref = artifact(args.rust / size / f"{rust_name}.png", args.out, "rust", w) if rust_name else None
            # In a reused directory a prior passing PNG must not hide a rejection.
            frame = artifact(args.go / "rejected" / size / f"{name}.png", args.out, "rejected", w, optional=True)
            status = "rejected"
            if frame is None:
                frame = artifact(args.go / size / f"{name}.png", args.out, "go", w, optional=True)
                status = "captured; review required" if frame else "missing"
            if status in ("rejected", "missing"):
                unavailable.append(f"{name}/{size}: {status}")
            row = {"scene": name, "width": w, "height": 800,
                   "variant": scene["variant"], "mapping": scene["mapping"], "status": status,
                   "notes": scene["notes"], "rust_scene": rust_name, "rust": ref, "go": frame}
            for control, caption in CONTROLS.get(name, {}).items():
                rel = Path("controls") / size / f"{control}.png"
                sample = artifact(args.go / "rejected" / rel, args.out, "rejected/controls", w, optional=True)
                status = "rejected" if sample else "captured; review required"
                if sample:
                    unavailable.append(f"{control}/{size}: {status}")
                else:
                    sample = artifact(args.go / rel, args.out, "controls", w, optional=True)
                if sample:
                    row.setdefault("controls", []).append(dict(sample, name=control, caption=caption, status=status))
            index["captures"].append(row)
    (args.out / "index.json").write_text(json.dumps(index, indent=2) + "\n")
    (args.out / "index.html").write_text(sheet(index))
    if unavailable and not args.allow_incomplete:
        parser.exit(1, "Incomplete capture matrix:\n" + "\n".join(unavailable) + "\n")
    print(f"{args.out / 'index.html'} · {len(index['captures'])} rows · {len(unavailable)} missing/rejected")


if __name__ == "__main__":
    main()
