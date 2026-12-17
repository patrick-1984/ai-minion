#!/usr/bin/env python3
"""Check or query the current Minion process map. Only --refresh writes into Git."""

import argparse
from collections import defaultdict
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

sys.dont_write_bytecode = True

import contract
import inventory
from contract import ensure
from inventory import ROOT

NATIVE = "2.4.1"


def native(capabilities):
    """Use a pinned public CLI. Resolve outside the checkout with lifecycle scripts off."""
    env = dict(os.environ, OPENSPEC_TELEMETRY="0", DO_NOT_TRACK="1")
    for key in ("GH_TOKEN", "GITHUB_TOKEN", "NODE_OPTIONS"):
        env.pop(key, None)
    with tempfile.TemporaryDirectory() as work:
        loader = """
const path = require('node:path');
const bin = process.env.PATH.split(path.delimiter)[0];
const dir = path.resolve(bin, '../@fission-ai/openspec');
const pkg = require(path.join(dir, 'package.json'));
if (pkg.name !== '@fission-ai/openspec' || pkg.version !== process.argv[1]) process.exit(1);
console.log(path.join(dir, 'bin/openspec.js'));
"""
        cli = subprocess.run(
            ["npx", "--yes", "--ignore-scripts", "--package=@fission-ai/openspec@" + NATIVE,
             "--", "node", "-e", loader, NATIVE],
            env=env, cwd=work, stdout=subprocess.PIPE, text=True, timeout=150, check=True
        ).stdout.strip()
    ensure(Path(cli).is_absolute() and Path(cli).is_file(), "OpenSpec CLI not found")
    for target in ("--all", "--archived"):
        result = subprocess.run(
            ["node", cli, "validate", target, "--strict", "--no-interactive", "--json"],
            cwd=ROOT, env=env, text=True, stdout=subprocess.PIPE, timeout=180
        )
        report = json.loads(result.stdout)
        if result.returncode or report["summary"]["totals"]["failed"]:
            errors = [item for item in report["items"] if not item["valid"]]
            raise ValueError(f"OpenSpec {target} failed: {errors[:5]}")
        if target == "--all":
            ids = {x["id"] for x in report["items"] if x["type"] == "spec"}
            ensure(ids == capabilities, f"OpenSpec selection differs: {sorted(ids ^ capabilities)}")


def tracked():
    paths = inventory.run("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
    return set(paths.rstrip("\0").split("\0"))


def read(live=False, strict=False):
    files = tracked()
    registry = inventory.read_registry()
    inventory.compare_api(registry)
    if live:
        actual = inventory.discover()
        delta = sorted(k for k in actual.keys() | registry.keys() if actual.get(k) != registry.get(k))
        ensure(not delta, f"registration drift: {delta[:12]}. Review, refresh and map the change.")
    specs = sorted(contract.SPECS.rglob("spec.md"))
    capabilities = {p.parent.name for p in specs}
    ensure(specs and len(specs) == len(capabilities), "empty or ambiguous capability tree")
    for path in contract.SPECS.iterdir():
        if path.is_dir() and not path.name.startswith("."):
            ensure((path / "spec.md").is_file(), f"missing spec.md under {path.name}")
    scope = contract.read_scope(files, capabilities)
    edges = [e for p in specs for e in contract.parse(p, files, registry)]
    nodes = contract.graph(edges)
    unused = set(registry) - {s for e in edges for s in e["source"]}
    ensure(not unused, f"unmapped registrations: {sorted(unused)[:14]}")
    if strict:
        native(capabilities)
    counts = dict(files=len(scope), registrations=len(registry), capabilities=len(capabilities),
                  requirements=len({(e["spec"], e["requirement"]) for e in edges}),
                  scenarios=len({(e["spec"], e["line"]) for e in edges}),
                  states=len(nodes), transitions=len(edges),
                  manual=sum("manual" in e["via"] for e in edges),
                  selectors=len({e["test"] for e in edges}))
    return dict(counts=counts, edges=edges, scope=scope, registry=registry)


def references(edge):
    return {edge["spec"], edge["test"].split("::")[0], *edge.get("paths", []),
            *(name[5:] for name in edge["source"] if name.startswith("code:"))}


def related(edges, chosen):
    """Return all edges connected through shared states, in either direction."""
    adj = defaultdict(set)
    for e in edges:
        adj[e["from"]].add(e["to"])
        adj[e["to"]].add(e["from"])
    nodes = contract.walk({e["from"] for e in chosen}, adj)
    return {e["id"] for e in edges if e["from"] in nodes}


def impact(data, paths):
    files = set(paths)
    affected = {data["scope"][p][1] for p in files if p in data["scope"]}
    targets = [e for e in data["edges"] if references(e) & files]
    matched = set().union(*(references(e) & files for e in targets))
    unresolved = files - matched - data["scope"].keys()
    primary = {e["id"] for e in targets}
    # A primary file assignment is a fallback for indirect inputs such as
    # migrations, templates, helpers and test data with no named edge.
    seeds = [e for e in data["edges"] if e["id"] in primary or e["capability"] in affected]
    connected = related(data["edges"], seeds)
    return dict(direct=sorted(primary), owners=sorted(affected), review=sorted(connected),
                unclassified=sorted(unresolved))


def search(data, query):
    exact = [e for e in data["edges"] if e["id"] == query]
    if exact:
        return exact
    exact = [e for e in data["edges"] if query in e["source"] or query in references(e)
             or query in (e["from"], e["to"], e["capability"], e["test"])]
    if exact:
        return exact
    if query in data["scope"]:
        return [e for e in data["edges"] if e["capability"] == data["scope"][query][1]]
    words = query.lower().split()
    matches = []
    for edge in data["edges"]:
        fields = [edge[k] for k in ("id", "from", "to", "actor", "event", "outcome",
                                    "requirement", "scenario", "text", "test")]
        text = " ".join(fields + edge["source"] + edge.get("paths", [])).lower()
        if all(word in text for word in words):
            matches.append(edge)
    return matches


def destination(path):
    resolved = path.expanduser().resolve()
    ensure(not resolved.is_relative_to(ROOT), "store generated reports outside the checkout")
    return resolved


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--live", action="store_true", help="compare source and native Linux registrations")
    parser.add_argument("--strict", action="store_true", help="also run pinned native OpenSpec validation")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--refresh", action="store_true", help="rewrite registrations.tsv for review")
    mode.add_argument("--find", metavar="TEXT", help="lookup by ID, registration, file or keywords")
    mode.add_argument("--impact", metavar="FILE", nargs="+", help="list direct and connected review scope")
    mode.add_argument("--map", metavar="HTML", type=Path, help="write the standalone interactive map")
    mode.add_argument("--report", metavar="JSON", type=Path, help="write the complete derived model")
    parser.add_argument("--json", action="store_true", help="machine-readable lookup, counts or impact")
    parser.add_argument("--limit", type=int, default=8, help="text search result limit")
    args = parser.parse_args()
    if args.refresh:
        ensure(not args.live and not args.strict, "review refresh output before validating")
        inventory.refresh()
        return
    data = read(args.live, args.strict)
    if args.find:
        results = search(data, args.find)
        ensure(results, f"no match for {args.find}")
        if args.json:
            print(json.dumps(results, ensure_ascii=False))
        else:
            for e in results[:max(1, args.limit)]:
                print(f"{e['id']}  {e['from']} -> {e['to']}  ({e['outcome']})")
                print(e["text"])
                print(f"{e['spec']}:{e['line']}  {e['test']}\n")
            if len(results) > max(1, args.limit):
                print(f"{len(results)} matches. Narrow the query or change --limit.")
        return
    if args.impact:
        result = impact(data, args.impact)
        if args.json:
            print(json.dumps(result))
        else:
            print("Direct:", ", ".join(result["direct"]) or "none")
            print("Primary file owners:", ", ".join(result["owners"]) or "none")
            print(f"Connected scope: {len(result['review'])} transitions. Use --json for IDs.")
            if result["unclassified"]:
                print("Review separately:", ", ".join(result["unclassified"]))
        return
    if args.map:
        from present import render
        destination(args.map).write_text(render(data), encoding="utf-8")
    if args.report:
        destination(args.report).write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n")
    if args.json:
        print(json.dumps(data["counts"]))
    else:
        print("Minion OpenSpec  " + "  ".join(f"{key}={value}" for key, value in data["counts"].items()))
        print("Structural validation only. A test reference does not establish a passing run.")


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, subprocess.SubprocessError) as error:
        if isinstance(error, subprocess.CalledProcessError) and error.stderr:
            print(error.stderr.rstrip(), file=sys.stderr)
        sys.exit(f"specmap: {error}")
