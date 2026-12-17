"""Isolated checks for Minion's source inventory and transition validation."""

import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import contract
import inventory


def transition(key="open", before="closed", after="open", **overrides):
    edge = {
        "id": f"example.{key}",
        "from": f"example.{before}",
        "to": f"example.{after}",
        "actor": "operator",
        "event": key,
        "outcome": "accepted",
        "expect": {"opened": True},
        "source": ["code:internal/example/open.go", "op:example_open"],
        "test": "internal/example/open_test.go::TestOpen",
        "via": ["test"],
        "logs": [],
        "noLog": "The check reads a completed result.",
    }
    edge.update(overrides)
    return edge


class RepositoryFixture(unittest.TestCase):
    def setUp(self):
        work = tempfile.TemporaryDirectory()
        self.addCleanup(work.cleanup)
        self.root = Path(work.name)
        self.specs = self.root / "openspec/specs"
        self.scope = self.root / "openspec/context/scope.tsv"
        self.registry = self.root / "openspec/context/registrations.tsv"
        self.addCleanup(contract.source_text.cache_clear)
        self.addCleanup(contract.test_names.cache_clear)
        contract.source_text.cache_clear()
        contract.test_names.cache_clear()
        self.enterContext(patch.multiple(contract, ROOT=self.root, SPECS=self.specs, SCOPE=self.scope))
        self.enterContext(patch.multiple(inventory, ROOT=self.root, REGISTRY=self.registry))

    def put(self, name, text):
        path = self.root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")
        return path


class AnnotationTests(RepositoryFixture):
    source = "internal/example/open.go"
    evidence = "internal/example/open_test.go"

    def setUp(self):
        super().setUp()
        self.files = {self.source, self.evidence}
        self.known = {"op:example_open"}
        self.put(self.source, "package example\n")
        self.put(self.evidence, "package example\n\nfunc TestOpen(t *testing.T) {}\n")

    def verify(self, edge):
        contract.verify_edge(edge, "contract fixture", self.files, self.known)

    def parse(self, document):
        path = self.put("openspec/specs/example/spec.md", document)
        return list(contract.parse(path, self.files, self.known))

    def document(self, *, heading="### Requirement: Open the result", when="- **WHEN** a caller opens it",
                 then="- **THEN** the result is available", annotation=None):
        if annotation is None:
            annotation = "<!-- transition " + json.dumps(transition(entry=True, end=True)) + " -->"
        return (
            "# Example Specification\n\n"
            "## Purpose\n\nAn isolated contract fixture.\n\n"
            "## Requirements\n\n"
            f"{heading}\n\n"
            "The example SHALL return the result.\n\n"
            f"#### Scenario: An opened result\n\n{when}\n{then}\n\n{annotation}\n"
        )

    def test_displayed_links_must_agree_with_the_transition(self):
        ref = f"[Source](../../../{self.source}) · [TestOpen](../../../{self.evidence})"
        doc = self.document().replace("<!-- transition", ref + "\n\n<!-- transition")
        self.assertEqual(len(self.parse(doc)), 1)
        for old in (self.source, self.evidence):
            with self.subTest(path=old), self.assertRaisesRegex(ValueError, "displayed source"):
                self.parse(doc.replace(old, "other.go", 1))

    def test_reads_scenario_and_ignores_fenced_examples(self):
        fenced = '\n```md\n<!-- transition {"ignored":true} -->\n```\n'
        rows = self.parse(self.document() + fenced)
        self.assertEqual(len(rows), 1)
        self.assertEqual(rows[0]["id"], "example.open")
        self.assertEqual(rows[0]["capability"], "example")
        self.assertEqual(rows[0]["requirement"], "Open the result")
        self.assertEqual(rows[0]["scenario"], "An opened result")
        self.assertNotIn("ignored", rows[0]["text"])

    def test_fenced_transition_does_not_satisfy_scenario(self):
        annotation = "<!-- transition " + json.dumps(transition()) + " -->"
        fenced = f"~~~~text\n{annotation}\n~~~~"
        with self.assertRaisesRegex(ValueError, "scenario lacks a transition"):
            self.parse(self.document(annotation=fenced))

    def test_refuses_unpaired_or_misplaced_scenario(self):
        cases = [
            (self.document(heading="### Wrong heading"), "expected Requirement or Scenario"),
            (self.document(when="WHEN unformatted"), "missing WHEN"),
            (self.document(then="- **THEN**"), "missing THEN"),
            (self.document(annotation=""), "scenario lacks a transition"),
            (self.document() + "\n```md\n", "unfinished code block"),
        ]
        for text, reason in cases:
            with self.subTest(reason=reason), self.assertRaisesRegex(ValueError, reason):
                self.parse(text)

    def test_refuses_duplicate_scenario_and_annotation_before_scenario(self):
        text = self.document()
        scenario = text[text.index("#### Scenario:"):]
        with self.assertRaisesRegex(ValueError, "duplicate or misplaced scenario"):
            self.parse(text + "\n" + scenario)
        annotation = "<!-- transition " + json.dumps(transition()) + " -->"
        text = text.replace("#### Scenario:", annotation + "\n#### Scenario:")
        with self.assertRaisesRegex(ValueError, "misplaced or invalid transition"):
            self.parse(text)

    def test_refuses_duplicate_members_and_truncated_json(self):
        raw = json.dumps(transition())
        duplicate = '{"id":"example.other",' + raw[1:]
        annotation = "<!-- transition " + duplicate + " -->"
        with self.assertRaisesRegex(ValueError, "duplicate JSON key id"):
            self.parse(self.document(annotation=annotation))
        with self.assertRaisesRegex(ValueError, "Expecting value"):
            self.parse(self.document(annotation='<!-- transition {"id": } -->'))

    def test_refuses_nonfinite_expectations_including_overflow(self):
        for value in ["NaN", "Infinity", "-Infinity", "1e309"]:
            raw = json.dumps(transition(expect={"result": ["substitute"]})).replace('"substitute"', value)
            annotation = "<!-- transition " + raw + " -->"
            with self.subTest(value=value), self.assertRaisesRegex(ValueError, "non-finite value"):
                self.parse(self.document(annotation=annotation))

    def test_accepts_exact_go_and_kotlin_evidence_selectors(self):
        self.verify(transition())
        kt = "android/app/src/test/kotlin/ExampleTest.kt"
        self.put(kt, "class ExampleTest {\n    fun distinguishesAStoredResult() {}\n}\n")
        self.files.add(kt)
        self.verify(transition(test=kt + "::distinguishesAStoredResult"))
        with self.assertRaisesRegex(ValueError, "missing evidence selector"):
            self.verify(transition(test=kt + "::distinguishesAStored"))

    def test_requires_existing_exact_test_name(self):
        for evidence, reason in [
            (self.evidence + "::TestClosed", "missing evidence selector"),
            (self.evidence + "::TestO", "missing evidence selector"),
            (self.evidence, "specify a test by name"),
            ("internal/example/missing_test.go::TestOpen", "unknown or empty source"),
        ]:
            with self.subTest(evidence=evidence), self.assertRaisesRegex(ValueError, reason):
                self.verify(transition(test=evidence))

    def test_named_python_and_c_probes_are_supported_and_require_exact_definitions(self):
        py = "test/example.py"
        c = "clients/core/tests/example.c"
        self.put(py, "# hidden_selector is mentioned only in a comment\ndef test_receipt():\n    pass\n")
        self.put(c, "/* hidden_selector is mentioned only in a comment. */\nstatic void test_receipt(void) {}\n")
        self.files.update({py, c})
        for path in [py, c]:
            with self.subTest(path=path):
                self.verify(transition(test=path + "::test_receipt"))
                with self.assertRaisesRegex(ValueError, "missing evidence selector"):
                    self.verify(transition(test=path + "::hidden_selector"))
                with self.assertRaisesRegex(ValueError, "specify a test by name"):
                    self.verify(transition(test=path))

    def test_guide_citation_only_counts_as_manual_evidence(self):
        guide = "docs/example.md"
        self.put(guide, "# Manual protocol check\n")
        self.files.add(guide)
        with self.assertRaisesRegex(ValueError, "guide is manual evidence only"):
            self.verify(transition(test=guide))
        with self.assertRaisesRegex(ValueError, "guide is manual evidence only"):
            self.verify(transition(test=guide + "::Manual protocol check", via=["manual", "test"]))
        self.verify(transition(test=guide, via=["manual"]))
        self.verify(transition(test=guide + "::Manual protocol check", via=["manual"]))

    def test_whole_shell_harness_requires_a_shebang(self):
        full = "test/full.sh"
        fragment = "test/fragment.sh"
        self.put(full, "#!/bin/sh\nexit 0\n")
        self.put(fragment, "exit 0\n")
        self.files.update({full, fragment})
        self.verify(transition(test=full))
        with self.assertRaisesRegex(ValueError, "complete shell harness"):
            self.verify(transition(test=fragment))

    def test_rejects_untracked_empty_and_symlinked_source(self):
        self.put("internal/example/untracked.go", "package example\n")
        empty = self.put("internal/example/empty.go", "")
        link = self.root / "internal/example/linked.go"
        link.symlink_to(self.root / self.source)
        self.files.update({empty.relative_to(self.root).as_posix(), link.relative_to(self.root).as_posix()})
        for path in ["untracked.go", "empty.go", "linked.go"]:
            with self.subTest(path=path), self.assertRaisesRegex(ValueError, "unknown or empty source"):
                self.verify(transition(source=["code:internal/example/" + path]))

    def test_rejects_unknown_registration_and_missing_source_anchor(self):
        with self.assertRaisesRegex(ValueError, "unknown registration op:example_closed"):
            self.verify(transition(source=["code:" + self.source, "op:example_closed"]))
        with self.assertRaisesRegex(ValueError, "missing implementation path"):
            self.verify(transition(source=["op:example_open"]))

    def test_rejects_malformed_transition_metadata(self):
        cases = [
            ({"id": "Upper Case"}, "invalid id"),
            ({"entry": 1}, "invalid entry"),
            ({"via": ["telepathy"]}, "unknown observation mode"),
            ({"source": ["code:" + self.source] * 2}, "empty or repeated source"),
            ({"expect": {}}, "needs observable fields"),
            ({"expect": {"receipt": True}, "absent": ["receipt"]}, "contradictory absence"),
            ({"equal": [["current", "current"]]}, "invalid comparison pair"),
            ({"requires": ["refused"]}, "incomplete outcomes"),
            ({"sequence": []}, "invalid sequence"),
            ({"guard": ""}, "empty guard"),
            ({"logs": ["invalid"], "noLog": "quiet"}, "invalid event@sink"),
            ({"logs": ["changed@audit"], "noLog": "quiet"}, "contradictory log policy"),
            ({"notes": "unrecognized metadata"}, "unexpected.*notes"),
        ]
        for overrides, reason in cases:
            with self.subTest(reason=reason), self.assertRaisesRegex(ValueError, reason):
                self.verify(transition(**overrides))

    def test_self_loop_requires_a_reason_and_state_changes_refuse_it(self):
        with self.assertRaisesRegex(ValueError, "explain the self-loop"):
            self.verify(transition(after="closed"))
        with self.assertRaisesRegex(ValueError, "stay on a state change"):
            self.verify(transition(stay="Wait until ready."))
        self.verify(transition(after="closed", stay="Retry when shown the next valid option."))


class GraphTests(unittest.TestCase):
    def test_recovery_branch_and_contiguous_handoff(self):
        start = transition("request", "ready", "waiting", entry=True)
        refused = transition("refused", "waiting", "ready", event="commit",
                             outcome="interrupted", requires=["interrupted", "completed"])
        completed = transition("complete", "waiting", "finished", event="commit",
                               outcome="completed", end=True, sequence=["example.request"],
                               handoff={"after": "example.request", "from": "client", "to": "worker"})
        nodes = contract.graph([start, refused, completed])
        self.assertEqual(nodes, {"example.ready", "example.waiting", "example.finished"})

    def test_accepts_an_intentional_resting_state(self):
        start = transition("ready", "initial", "ready", entry=True)
        poll = transition("poll", "ready", "ready", stay="The operator can act again.")
        self.assertEqual(contract.graph([start, poll]), {"example.initial", "example.ready"})

    def test_refuses_duplicate_transition_and_unguarded_duplicate_branch(self):
        start = transition(entry=True, end=True)
        with self.assertRaisesRegex(ValueError, "duplicate transition example.open"):
            contract.graph([start, start.copy()])
        duplicate_branch = dict(start, id="example.other", to="example.other")
        with self.assertRaisesRegex(ValueError, "ambiguous branch"):
            contract.graph([start, duplicate_branch])

    def test_requires_every_declared_result_branch(self):
        start = transition(entry=True, end=True, requires=["accepted", "rejected"])
        with self.assertRaisesRegex(ValueError, "missing outcomes.*rejected"):
            contract.graph([start])

    def test_rejects_missing_entry_open_end_and_disconnected_components(self):
        cases = [
            ([transition(end=True)], "no entry state"),
            ([transition(entry=True)], "open end.*example.open"),
            ([transition(entry=True, end=True), transition("unseen", "unseen", "ended", end=True)],
             "unreachable.*example.unseen"),
            ([transition(entry=True, end=True), transition("move", "open", "ended", end=True)],
             "outgoing from terminal.*example.open"),
            ([transition(entry=True), transition("loop", "open", "closed")],
             "no exit or intentional stay"),
        ]
        for edges, reason in cases:
            with self.subTest(reason=reason), self.assertRaisesRegex(ValueError, reason):
                contract.graph(edges)

    def test_rejects_unknown_and_noncontiguous_predecessors(self):
        start = transition("request", "ready", "waiting", entry=True)
        side = transition("side", "ready", "elsewhere", end=True)
        for previous in ["example.missing", "example.side"]:
            finish = transition("finish", "waiting", "ended", end=True, sequence=[previous])
            with self.subTest(previous=previous), self.assertRaisesRegex(ValueError, "discontinuity at"):
                contract.graph([start, side, finish])

    def test_rejects_handoff_mismatch_and_missing_observation_mode(self):
        start = transition("request", "ready", "waiting", entry=True)
        cases = [
            ({"sequence": ["example.request"],
              "handoff": {"after": "example.other", "from": "source", "to": "recipient"}},
             "invalid handoff"),
            ({"sequence": ["example.request"], "via": ["test", "browser"]}, "discontinuity at example.request"),
        ]
        for overrides, reason in cases:
            finish = transition("finish", "waiting", "ended", end=True, **overrides)
            with self.subTest(reason=reason), self.assertRaisesRegex(ValueError, reason):
                contract.graph([start, finish])


class ScopeTests(RepositoryFixture):
    def setUp(self):
        super().setUp()
        self.files = {"internal/example/example.go", "internal/example/testdata/result.json",
                      "openspec/specs/example/spec.md", "scripts/specmap/check.py",
                      ".github/pull_request_template.md"}
        self.valid = (
            "internal/example/example.go\truntime\texample\n"
            "internal/example/testdata/result.json\tfixture\texample\n"
        )

    def read(self, text):
        self.put(self.scope.relative_to(self.root), text)
        return contract.read_scope(self.files, {"example"})

    def test_scope_accepts_exact_product_files_and_excludes_its_own_workspace(self):
        result = self.read(self.valid)
        self.assertEqual(result["internal/example/example.go"], ("runtime", "example"))
        self.assertEqual(set(result), {"internal/example/example.go", "internal/example/testdata/result.json"})

    def test_scope_detects_source_additions_and_removed_or_extra_rows(self):
        self.files.add("internal/example/new.go")
        with self.assertRaisesRegex(ValueError, "unclassified or removed files.*new.go"):
            self.read(self.valid)
        self.files.remove("internal/example/new.go")
        with self.assertRaisesRegex(ValueError, "unclassified or removed files.*deleted.go"):
            self.read(self.valid + "internal/example/deleted.go\truntime\texample\n")

    def test_scope_rejects_duplicate_rows_unknown_roles_and_unknown_owners(self):
        cases = [
            (self.valid + self.valid, "invalid scope row"),
            (self.valid.replace("runtime", "other"), "invalid scope row"),
            (self.valid.replace("\texample\n", "\tmissing\n"), "invalid scope row"),
            (self.valid + "only-one-field\n", "unpack"),
        ]
        for text, reason in cases:
            with self.subTest(text=text), self.assertRaisesRegex(ValueError, reason):
                self.read(text)


class InventoryTests(RepositoryFixture):
    known = {"op:example_open": "worker GET,POST", "thin:example_open": "clients/core/mt_worker.c"}

    def registry_sources(self):
        self.put("internal/ops/catalog.go", 'package ops\nconst OpenAPIPath = "/api/v1/ops"\n')
        self.put("internal/hub/api/routes.go", '\n'.join([
            "package api", 'const Prefix = "/api/v1/"',
            "const (", '    ExamplePath = Prefix + "example"', ")",
            "func mount() {", '    mux.Handle("GET "+ExamplePath, example)', "}",
        ]))
        self.put("clients/core/mt_worker.c", 'static const char *OPS[] = {"example_open"};\n')

    def test_static_registry_detects_route_feature_frame_migration_and_thin_changes(self):
        self.registry_sources()
        self.put("internal/proto/feature.go", 'const FeatureExample = "example.v1"\nconst TypeReceipt = "receipt"\n')
        self.put("internal/worker/agent/local.go", 'const OpLocalExample = "example_local"\n')
        self.put("internal/hub/store/migrations/0001_option.sql", "CREATE TABLE sample (id TEXT);\n")
        self.put(".github/workflows/fixture.yml", "name: example\n")
        initial = dict(inventory.source_rows())
        self.assertEqual(initial["http:GET /api/v1/example"], "internal/hub/api/routes.go")
        for key in ["feature:example.v1", "frame:receipt", "local:example_local",
                    "migration:hub/0001_option", "thin:example_open", "workflow:fixture.yml"]:
            self.assertIn(key, initial)
        self.put("clients/core/mt_worker.c", 'static const char *OPS[] = {"example_close"};\n')
        self.put("internal/proto/feature.go", 'const FeatureExample = "example.v2"\n')
        changed = dict(inventory.source_rows())
        self.assertEqual(changed.keys() - initial.keys(), {"thin:example_close", "feature:example.v2"})
        self.assertEqual(initial.keys() - changed.keys(), {"thin:example_open", "feature:example.v1", "frame:receipt"})

    def test_static_mux_resolves_a_top_level_derived_route_constant(self):
        self.registry_sources()
        self.put("internal/hub/api/routes.go", '\n'.join([
            "package api", 'const Prefix = "/api/v1/"',
            'const ExamplePath = Prefix + "example"',
            "func mount() {", '    mux.Handle("GET "+ExamplePath, example)', "}",
        ]))
        self.assertEqual(dict(inventory.mux_routes()), {
            "http:GET /api/v1/example": "internal/hub/api/routes.go",
        })

    def test_android_registry_distinguishes_flavor_and_component_authority(self):
        self.registry_sources()
        self.put("android/app/src/main/AndroidManifest.xml", """
            <manifest xmlns:android="http://schemas.android.com/apk/res/android">
              <application>
                <service android:name=".Example" android:exported="false">
                  <intent-filter><action android:name="example.B"/></intent-filter>
                  <intent-filter><action android:name="example.A"/></intent-filter>
                </service>
              </application>
            </manifest>
        """)
        self.put("android/app/src/deviceControl/AndroidManifest.xml", """
            <manifest xmlns:android="http://schemas.android.com/apk/res/android">
              <application>
                <service android:name=".Example" android:exported="true" android:permission="example.PRIVATE"/>
              </application>
            </manifest>
        """)
        rows = dict(inventory.source_rows())
        self.assertEqual(rows["android:app/main/Example"],
                         "service exported=false permission=- actions=example.A,example.B")
        self.assertEqual(rows["android:app/deviceControl/Example"],
                         "service exported=true permission=PRIVATE actions=-")

    def test_unresolved_mux_path_and_missing_thin_catalog_fail(self):
        self.registry_sources()
        self.put("internal/hub/api/routes.go", 'mux.Handle(UnknownPath, handler)\n')
        with self.assertRaisesRegex(ValueError, "unresolved mux registration.*UnknownPath"):
            list(inventory.source_rows())
        self.put("internal/hub/api/routes.go", "")
        self.put("clients/core/mt_worker.c", "/* No operation catalog. */\n")
        with self.assertRaisesRegex(ValueError, "thin operation table missing"):
            list(inventory.source_rows())

    def test_live_and_static_registration_overlap_is_refused(self):
        with patch.object(inventory, "registry_lines", return_value=["op:example_open\tworker POST"]), \
             patch.object(inventory, "source_rows", return_value=[("op:example_open", "duplicate source")]):
            with self.assertRaisesRegex(ValueError, "duplicate or malformed registration.*example_open"):
                inventory.discover()

    def test_discovery_combines_native_and_static_registrations(self):
        self.registry_sources()
        with patch.object(inventory, "registry_lines", return_value=["op:example_open\tworker POST"]):
            discovered = inventory.discover()
        self.assertEqual(discovered["op:example_open"], "worker POST")
        self.assertEqual(discovered["thin:example_open"], "clients/core/mt_worker.c")
        self.assertEqual(discovered["http:GET /api/v1/example"], "internal/hub/api/routes.go")

    def test_registry_file_rejects_duplicate_and_invalid_values(self):
        name = self.registry.relative_to(self.root)
        self.put(name, "op:example_open\tworker POST\n")
        self.assertEqual(inventory.read_registry(), {"op:example_open": "worker POST"})
        for suffix in ["op:example_open\tworker GET\n", "op:other\t\n", "op:other\tworker\tPOST\n"]:
            self.put(name, "op:example_open\tworker POST\n" + suffix)
            with self.subTest(suffix=suffix), self.assertRaisesRegex(ValueError, "duplicate or malformed registration"):
                inventory.read_registry()

    def test_openapi_parity_rejects_changed_method_unknown_path_and_uncatalogued_thin_op(self):
        def write(paths):
            self.put("docs/api/openapi.json", json.dumps({"paths": paths}))

        path = "/api/v1/ops/example_open"
        expected = {path: {"get": {}, "post": {}}}
        write(expected)
        inventory.compare_api(self.known)
        write({path: {"post": {}}})
        with self.assertRaisesRegex(ValueError, "OpenAPI method or path drift.*example_open"):
            inventory.compare_api(self.known)
        write(expected | {"/api/v1/ops/extra": {"get": {}}})
        with self.assertRaisesRegex(ValueError, "OpenAPI method or path drift.*extra"):
            inventory.compare_api(self.known)
        write(expected)
        with self.assertRaisesRegex(ValueError, "thin operation outside catalog.*unknown"):
            inventory.compare_api(self.known | {"thin:unknown": "clients/core/mt_worker.c"})


class CurrentRepositoryControls(unittest.TestCase):
    def test_current_source_registry_uses_real_product_paths(self):
        rows = dict(inventory.source_rows())
        self.assertEqual(rows["thin:session_snapshot"], "clients/core/mt_worker.c")
        self.assertEqual(rows["http:GET /healthz"], "internal/hub/server/health.go")
        self.assertIn("exported=true", rows["android:app/main/MainActivity"])
        self.assertEqual(rows["migration:hub/0054_access_removal"],
                         "internal/hub/store/migrations/0054_access_removal.sql")

    def test_current_go_selector_tracks_the_protocol_implementation(self):
        evidence = "internal/proto/version_test.go"
        source = "internal/proto/version.go"
        edge = transition(source=["code:" + source], test=evidence + "::TestCurrentIsThreePointZero", entry=True, end=True)
        contract.verify_edge(edge, "real Worker protocol control", {evidence, source}, set())
        self.assertEqual(contract.graph([edge]), {"example.closed", "example.open"})


if __name__ == "__main__":
    unittest.main()
