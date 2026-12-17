"""Render one portable page from the same model the CLI queries."""
import json
from pathlib import Path
from inventory import run

HERE = Path(__file__).resolve().parent


def render(data):
    template = (HERE / "map.html").read_text()
    dirty = bool(run("git", "status", "--porcelain").strip())
    payload = dict(data, revision="main" if dirty else run("git", "rev-parse", "HEAD").strip())
    encoded = json.dumps(payload, ensure_ascii=False, separators=(",", ":"), allow_nan=False)
    # An example inside a scenario can contain literal HTML, including
    # script delimiters. Keep the payload inert until it is parsed as JSON.
    encoded = encoded.replace("<", "\\u003c").replace(">", "\\u003e").replace("&", "\\u0026")
    return (template.replace("/* STYLE */", (HERE / "map.css").read_text())
            .replace("/* BEHAVIOR */", (HERE / "map.js").read_text())
            .replace("/* MODEL */", encoded))
