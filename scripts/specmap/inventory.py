"""Reconcile Minion registrations independently of the scenario text."""

import json
import re
import subprocess
import sys
import tempfile
import xml.etree.ElementTree as ET
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
REGISTRY = ROOT / "openspec/context/registrations.tsv"
ANDROID = "{http://schemas.android.com/apk/res/android}"


def run(*args):
    return subprocess.run(args, cwd=ROOT, text=True, capture_output=True,
                          check=True, timeout=300).stdout


def production(folder):
    for path in sorted((ROOT / folder).rglob("*.go")):
        if not path.name.endswith("_test.go") and "testdata" not in path.parts:
            yield path.relative_to(ROOT).as_posix(), path.read_text()


def registry_lines():
    # Build exactly the Linux CLI, module, setting and catalog registrations.
    # No Worker, server or MCP connection is started.
    if sys.platform != "linux" or run("go", "env", "GOOS").strip() != "linux":
        raise ValueError("the reference registration probe needs native Linux")
    yield from run("go", "run", "./scripts/specmap").splitlines()
    with tempfile.TemporaryDirectory() as work:
        overlay = Path(work) / "routes.json"
        # Compile a test-only probe alongside the private registry. The Go
        # overlay never modifies the product source or a running server.
        overlay.write_text(json.dumps({"Replace": {
            str(ROOT / "internal/hub/web/specmap_test.go"):
                str(Path(__file__).resolve().with_name("routes_test.go.txt"))}}))
        out = run("go", "test", "-count=1", "-overlay", str(overlay), "-v",
                  "-run", "^TestOpenSpecRegistry$", "./internal/hub/web")
        if "--- PASS: TestOpenSpecRegistry " not in out:
            raise ValueError("web probe did not run")
        for line in out.splitlines():
            if "registry web:" in line:
                yield line.split("registry ", 1)[1]


def mux_routes():
    """Direct ServeMux mounts outside the page registry and operation catalog."""
    constants = {}
    files = list(production("internal/hub"))
    for path, text in files + list(production("internal/transport")) + list(
            production("internal/proto")) + list(production("internal/ops")):
        for name, value in re.findall(
                r'(?m)^\s*(?:const )?(\w*Path\w*|path[A-Z]\w+|Prefix)\s*=\s*"([^"]+)"', text):
            constants[Path(path).parent.name + "." + name] = value
    constants["api.CatalogPath"] = constants["ops.OpenAPIPath"]
    for path, text in files:
        pkg = Path(path).parent.name
        for key, suffix in re.findall(
                r'(?m)^\s*(?:const )?(\w+Path)\s*=\s*Prefix\s*\+\s*"([^"]+)"', text):
            constants[pkg + "." + key] = constants[pkg + ".Prefix"] + suffix
        for expr in re.findall(r'(?m)^\s*(?:rt\.)?mux\.Handle(?:Func)?\(([^,\n]+),', text):
            if expr in ("p.Pattern", "rt.Pattern", 'a.Method+" "+a.Pattern', '"/"'):
                continue  # registered pages, alias expansion and the catch-all
            pattern = ""
            for term in expr.split("+"):
                term = term.strip()
                if term.startswith('"'):
                    pattern += json.loads(term)
                else:
                    symbol = term if "." in term else pkg + "." + term
                    if symbol not in constants:
                        raise ValueError(f"unresolved mux registration {path}: {expr}")
                    pattern += constants[symbol]
            yield "http:" + pattern, path
        for method, route, op in re.findall(
                r'AddAlias\(api.Alias\{Method: http.Method(\w+), Pattern: "([^"]+)", Op: ops\.(\w+)', text):
            yield f"http:{method.upper()} {route}", f"{path} {op}"


def source_rows():
    yield from mux_routes()
    for path, text in production("internal/proto"):
        for prefix, symbol, value in re.findall(
                r'(?m)^\s*(?:const )?(Feature|Type|Op)([A-Z]\w*)\s*=\s*"([^"]+)"', text):
            kind = {"Feature": "feature", "Type": "frame", "Op": "internal"}[prefix]
            yield f"{kind}:{value}", f"{path} {prefix}{symbol}"
    for path, text in production("internal/worker/agent"):
        for symbol, value in re.findall(
                r'(?m)^\s*(?:const )?(OpLocal\w+)\s*=\s*"([^"]+)"', text):
            yield "local:" + value, path + " " + symbol
    # Compare Android components per source set. The optional controller
    # overlay is deliberately distinguished from the base application.
    for path in sorted((ROOT / "android").glob("*/src/*/AndroidManifest.xml")):
        module, _, flavor, _ = path.relative_to(ROOT / "android").parts
        for node in ET.parse(path).findall("./application/*"):
            if node.tag not in ("activity", "activity-alias", "receiver", "service", "provider"):
                continue
            name = node.attrib[ANDROID + "name"].split(".")[-1]
            actions = sorted(a.attrib[ANDROID + "name"] for a in node.findall("intent-filter/action"))
            exported = node.get(ANDROID + "exported", "implicit")
            permission = node.get(ANDROID + "permission", "-").split(".")[-1]
            yield f"android:{module}/{flavor}/{name}", (
                f"{node.tag} exported={exported} permission={permission} actions={','.join(actions) or '-'}")
    thin = (ROOT / "clients/core/mt_worker.c").read_text()
    table = re.search(r'\bOPS\[\]\s*=\s*\{([^}]+)\}', thin)
    if not table:
        raise ValueError("thin operation table missing")
    for op in re.findall(r'"(\w+)"', table[1]):
        yield "thin:" + op, "clients/core/mt_worker.c"
    for path in sorted((ROOT / ".github/workflows").glob("*.y*ml")):
        yield "workflow:" + path.name, path.relative_to(ROOT).as_posix()
    for role in ("hub", "worker"):
        for path in sorted((ROOT / "internal" / role / "store/migrations").glob("*.sql")):
            yield "migration:" + role + "/" + path.stem, path.relative_to(ROOT).as_posix()


def add(rows, key, value):
    if key in rows or not key or not value or any(c in key + value for c in "\t\n\r"):
        raise ValueError(f"duplicate or malformed registration: {key!r}")
    rows[key] = value


def discover():
    rows = {}
    for line in registry_lines():
        add(rows, *line.split("\t", 1))
    for key, value in source_rows():
        add(rows, key, value)
    return rows


def read_registry():
    rows = {}
    for line in REGISTRY.read_text().splitlines():
        add(rows, *line.split("\t", 1))
    return rows


def compare_api(rows):
    paths = json.loads((ROOT / "docs/api/openapi.json").read_text())["paths"]
    live = {"/api/v1/ops/" + k[3:]: set(v.split()[1].lower().split(","))
            for k, v in rows.items() if k.startswith("op:")}
    for path in sorted(paths.keys() | live.keys()):
        if set(paths.get(path, {})) != live.get(path):
            raise ValueError(f"OpenAPI method or path drift: {path}")
    for key in rows:
        if key.startswith("thin:") and "op:" + key[5:] not in rows:
            raise ValueError(f"thin operation outside catalog: {key}")


def refresh():
    rows = discover()
    compare_api(rows)
    REGISTRY.write_text("".join(f"{key}\t{rows[key]}\n" for key in sorted(rows)))
    print(f"Wrote {len(rows)} registrations to {REGISTRY.relative_to(ROOT)}")
