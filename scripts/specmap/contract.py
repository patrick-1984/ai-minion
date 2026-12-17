"""Read the current Minion contract. Never include a proposed or archived rule."""

import ast
import json
import re
from collections import defaultdict, deque
from functools import lru_cache
from pathlib import Path

from inventory import ROOT

SPECS = ROOT / "openspec/specs"
SCOPE = ROOT / "openspec/context/scope.tsv"
ID = re.compile(r"[a-z0-9][a-z0-9.-]*")
ANNOTATION = re.compile(r"<!-- transition (.+) -->")
REQUIRED = {"id", "from", "to", "actor", "event", "outcome", "expect",
            "source", "test", "via", "logs"}
OPTIONAL = {"entry", "end", "guard", "requires", "stay", "paths", "noLog",
            "sequence", "handoff", "equal", "absent"}
MODES = {"test", "browser", "worker", "api", "telemetry", "manual"}
ROLES = {"runtime", "contract", "test", "fixture", "migration", "dependency",
         "build", "reference", "delivery", "asset", "generated", "example"}


def ensure(ok, message):
    if not ok:
        raise ValueError(message)


def nonempty(value):
    return isinstance(value, str) and value.strip() != ""


def distinct(values, allow_empty=False):
    return (isinstance(values, list) and (allow_empty or len(values) > 0)
            and all(nonempty(x) for x in values) and len(values) == len(set(values)))


def unique_keys(items):
    result = {}
    for key, value in items:
        ensure(key not in result, f"duplicate JSON key {key}")
        result[key] = value
    return result


@lru_cache(maxsize=None)
def source_text(name):
    return (ROOT / name).read_text(encoding="utf-8")


@lru_cache(maxsize=None)
def test_names(path):
    text = source_text(path)
    if path.endswith(".go"):
        return set(re.findall(r"^func\s+((?:Test|Benchmark|Fuzz|Example)\w*)\s*\(", text, re.M))
    if path.endswith(".kt"):
        return set(re.findall(r"\bfun\s+(\w+)\s*\(", text))
    if path.endswith(".py"):
        return {node.name for node in ast.walk(ast.parse(text))
                if isinstance(node, (ast.FunctionDef, ast.AsyncFunctionDef))}
    if path.endswith(".c"):
        return set(re.findall(r"^(?:static\s+)?(?:void|int)\s+(\w+)\s*\(", text, re.M))
    if path.endswith(".md"):
        return set(re.findall(r"^#{1,6} (.+)$", text, re.M))
    return None


def verify_edge(edge, where, files, known):
    ensure(isinstance(edge, dict), where + " needs a JSON object")
    missing, extra = REQUIRED - edge.keys(), edge.keys() - (REQUIRED | OPTIONAL)
    ensure(not missing and not extra, f"{where} missing {sorted(missing)}, unexpected {sorted(extra)}")
    for field in ("id", "from", "to", "actor", "event", "outcome", "test"):
        ensure(nonempty(edge[field]), f"{where} empty {field}")
    for field in ("id", "from", "to"):
        ensure(ID.fullmatch(edge[field]), f"{where} invalid {field} {edge[field]}")
    for field in ("entry", "end"):
        ensure(field not in edge or type(edge[field]) is bool, f"{where} invalid {field}")
    for field in ("source", "via", "paths", "requires", "absent"):
        if field in edge:
            ensure(distinct(edge[field]), f"{where} empty or repeated {field}")
    ensure(set(edge["via"]) <= MODES, where + " unknown observation mode")
    ensure(isinstance(edge["expect"], dict) and edge["expect"] and
           all(nonempty(k) for k in edge["expect"]), where + " needs observable fields")
    ensure(not set(edge.get("absent", [])) & edge["expect"].keys(), where + " contradictory absence")
    if "equal" in edge:
        ensure(isinstance(edge["equal"], list) and edge["equal"], where + " missing equality pairs")
        for pair in edge["equal"]:
            ensure(distinct(pair) and len(pair) == 2 and not set(pair) & set(edge.get("absent", [])),
                   where + " invalid comparison pair")
    if "sequence" in edge:
        ensure(isinstance(edge["sequence"], list) and edge["sequence"] and
               all(nonempty(x) for x in edge["sequence"]), where + " invalid sequence")
    if "guard" in edge:
        ensure(nonempty(edge["guard"]), where + " empty guard")
    if "requires" in edge:
        ensure(edge["outcome"] in edge["requires"], where + " incomplete outcomes")
    if edge["from"] == edge["to"]:
        ensure(nonempty(edge.get("stay")), where + " explain the self-loop and next action")
    else:
        ensure("stay" not in edge, where + " stay on a state change")
    ensure(distinct(edge["logs"], allow_empty=True) and
           all(re.fullmatch(r"[^@\s]+@[^@\s]+", s) for s in edge["logs"]),
           where + " invalid event@sink")
    if edge["logs"]:
        ensure("noLog" not in edge, where + " contradictory log policy")
    else:
        ensure(nonempty(edge.get("noLog")), where + " explain the quiet observation")
    # Reject NaN and infinities, including overflow from a syntactically valid
    # exponent. A browser reading the generated map requires real JSON.
    try:
        json.dumps(edge, allow_nan=False)
    except ValueError as exc:
        raise ValueError(f"{where} non-finite value") from exc
    paths = list(edge.get("paths", []))
    for ref in edge["source"]:
        if ref.startswith("code:"):
            paths.append(ref[5:])
        else:
            ensure(ref in known, f"{where} unknown registration {ref}")
    ensure(paths, where + " missing implementation path")
    test, _, selector = edge["test"].partition("::")
    for path in [*paths, test]:
        ensure(path in files and (ROOT / path).is_file() and not (ROOT / path).is_symlink()
               and (ROOT / path).stat().st_size, f"{where} unknown or empty source {path}")
    if test.endswith(".md"):
        ensure(edge["via"] == ["manual"], f"{where} a guide is manual evidence only")
    if selector:
        names = test_names(test)
        ensure(names is not None and selector in names,
               f"{where} missing evidence selector {edge['test']}")
    elif "test" in edge["via"]:
        ensure(test.endswith(".sh") and source_text(test).startswith("#!"),
               f"{where} specify a test by name or a complete shell harness")


def parse(path, files, known):
    capability = path.parent.name
    label = path.relative_to(ROOT).as_posix()
    ensure(path.parent.parent == SPECS and ID.fullmatch(capability), f"invalid spec location {label}")
    lines = path.read_text().splitlines()
    ensure(lines and lines[0].startswith("# "), f"{label} missing title")
    requirement = scenario = section = fence = ""
    seen = set()
    body = []
    transitions = []
    displayed = []
    start = 0

    def finish():
        if not scenario:
            return
        where = f"{label}:{start}"
        ensure(transitions, where + " scenario lacks a transition")
        for keyword in ["WHEN", "THEN"]:
            ensure(any(re.match(r"^\s*[-*] \*\*" + keyword + r"\*\*\s+\S", row)
                       for row in body), f"{where} missing {keyword}")
        if displayed:
            cited = {ref for edge in transitions for ref in edge["source"] if ref.startswith("code:")}
            test_paths = {edge["test"].split("::")[0] for edge in transitions}
            for impl, test in displayed:
                ensure("code:" + impl in cited and test in test_paths,
                       where + " displayed source or test differs from its transition")
        for edge in transitions:
            yield dict(edge, capability=capability, requirement=requirement, scenario=scenario,
                       spec=label, line=start, text="\n".join(body).strip())

    for number, line in enumerate(lines, 1):
        stripped = line.strip()
        where = f"{label}:{number}"
        if fence:
            if re.fullmatch(fence[0] + "{" + str(len(fence)) + ",}", stripped):
                fence = ""
            continue
        marker = re.match(r"^(`{3,}|~{3,})", stripped)
        if marker:
            fence = marker[1]
            continue
        if re.match(r"^#{1,4} ", line):
            yield from finish()
            scenario, body, transitions, displayed = "", [], [], []
            if line.startswith("## "):
                section, requirement = line[3:].strip(), ""
            elif line.startswith("### Requirement: "):
                requirement = line.split(": ", 1)[1].strip()
                ensure(section == "Requirements" and requirement, where + " misplaced requirement")
            elif line.startswith("#### Scenario: "):
                scenario = line.split(": ", 1)[1].strip()
                key = requirement, scenario
                ensure(requirement and scenario and key not in seen, where + " duplicate or misplaced scenario")
                seen.add(key)
                start = number
            elif line.startswith(("### ", "#### ")):
                raise ValueError(where + " expected Requirement or Scenario")
        elif "<!-- transition" in line:
            match = ANNOTATION.fullmatch(stripped)
            ensure(scenario and match, where + " misplaced or invalid transition")
            try:
                edge = json.loads(match[1], object_pairs_hook=unique_keys)
            except ValueError as exc:
                raise ValueError(f"{where} {exc}") from exc
            verify_edge(edge, where, files, known)
            transitions.append(edge)
        elif scenario and stripped.startswith("[Source]("):
            markup = re.fullmatch(r"\[Source\]\(\.\./\.\./\.\./([^)]+)\) · \[[^]]+\]\(\.\./\.\./\.\./([^)]+)\)", stripped)
            ensure(markup, where + " malformed source and test links")
            displayed.append(markup.groups())
        elif scenario:
            body.append(line)
    ensure(not fence and seen, f"{label} empty contract or unfinished code block")
    yield from finish()


def walk(seeds, links):
    visited = set(seeds)
    queue = deque(visited)
    while queue:
        for neighbor in links.get(queue.popleft(), ()):
            if neighbor not in visited:
                visited.add(neighbor)
                queue.append(neighbor)
    return visited


def graph(edges):
    by_id, forward, reverse = {}, defaultdict(set), defaultdict(set)
    branches, required = defaultdict(set), defaultdict(set)
    starts, stops, resting, variants = set(), set(), set(), set()
    for edge in edges:
        key, before, after = edge["id"], edge["from"], edge["to"]
        ensure(key not in by_id, f"duplicate transition {key}")
        by_id[key] = edge
        forward[before].add(after)
        reverse[after].add(before)
        if edge.get("entry"):
            starts.add(before)
        if edge.get("end"):
            stops.add(after)
        if before == after:
            resting.add(before)
        action = before, edge["actor"], edge["event"]
        variant = action, edge["outcome"], edge.get("guard")
        ensure(variant not in variants, f"{key} ambiguous branch {variant}")
        variants.add(variant)
        branches[action].add(edge["outcome"])
        required[action].update(edge.get("requires", []))
    for action, expected in required.items():
        missing = expected - branches[action]
        ensure(not missing, f"{action} missing outcomes {sorted(missing)}")
    for edge in edges:
        before = edge["from"]
        sequence = edge.get("sequence", [])
        handoff = edge.get("handoff")
        if "handoff" in edge:
            ensure(isinstance(handoff, dict) and set(handoff) == {"after", "from", "to"}
                   and all(nonempty(v) for v in handoff.values())
                   and (not sequence or sequence[-1] == handoff["after"]),
                   f"{edge['id']} invalid handoff")
            sequence = sequence or [handoff["after"]]
        for prior in reversed(sequence):
            ensure(prior in by_id and by_id[prior]["to"] == before and
                   set(edge["via"]) <= set(by_id[prior]["via"]),
                   f"{edge['id']} discontinuity at {prior}")
            before = by_id[prior]["from"]
    nodes = set(forward) | set(reverse)
    ensure(starts, "no entry state")
    for problem, bad in [
        ("outgoing from terminal", stops & forward.keys()),
        ("open end", nodes - forward.keys() - stops),
        ("unreachable", nodes - walk(starts, forward)),
        ("no exit or intentional stay", nodes - walk(stops | resting, reverse)),
    ]:
        ensure(not bad, f"{problem}: {sorted(bad)[:12]}")
    return nodes


def read_scope(files, capabilities):
    rows = {}
    for line in SCOPE.read_text().splitlines():
        path, role, owner = line.split("\t")
        ensure(path not in rows and role in ROLES and owner in capabilities, "invalid scope row: " + line)
        rows[path] = (role, owner)
    # Index the product and its evidence. Exclude only the specification
    # workspace, this checker and its own dedicated workflow.
    product = {s for s in files if not s.startswith(("openspec/", "scripts/specmap/"))
               and s != ".github/pull_request_template.md"}
    diff = product ^ rows.keys()
    ensure(not diff, f"unclassified or removed files: {sorted(diff)[:12]}")
    return rows
