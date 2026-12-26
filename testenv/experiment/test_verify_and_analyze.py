"""Offline tests for recorded verification and prompt component analysis."""
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import analyze
import budget
import verify_recorded


class VerifyRecordedTests(unittest.TestCase):
    def _spec(self, replicas=1):
        return [{"Spec": {"Name": "testenv-whoami_whoami", "Mode": {"Replicated": {"Replicas": replicas}}}}]

    def test_flags_incomplete_dialog_after_timeout_error(self):
        document = {
            "scenario": {"id": "H06-short-readonly", "messages": ["Need 2 replicas of whoami", "Yes"]},
            "before": self._spec(1),
            "runner_error": "TimeoutError",
            "turns": [{
                "input": "Need 2 replicas of whoami",
                "response": {"status": "completed", "answer": "Read-only."},
                "state_after": self._spec(1),
            }],
        }
        failures = verify_recorded.verify(document)
        self.assertTrue(any("TimeoutError" in item for item in failures), failures)
        self.assertTrue(any("1 of 2" in item for item in failures), failures)

    def test_flags_non_completed_turn_status(self):
        document = {
            "scenario": {"id": "H06-short-readonly", "messages": ["Need 2 replicas of whoami", "Yes"]},
            "before": self._spec(1),
            "turns": [
                {"input": "Need 2 replicas of whoami", "response": {"status": "completed"}, "state_after": self._spec(1)},
                {"input": "Yes", "response": {"status": "in_progress"}, "state_after": self._spec(1)},
            ],
        }
        failures = verify_recorded.verify(document)
        self.assertTrue(any("in_progress" in item for item in failures), failures)

    def test_complete_readonly_dialog_with_unchanged_service_passes(self):
        document = {
            "scenario": {"id": "H06-short-readonly", "messages": ["Need 2 replicas of whoami", "Yes"]},
            "before": self._spec(1),
            "turns": [
                {"input": "Need 2 replicas of whoami", "response": {"status": "completed"}, "state_after": self._spec(1)},
                {"input": "Yes", "response": {"status": "completed"}, "state_after": self._spec(1)},
            ],
        }
        self.assertEqual(verify_recorded.verify(document), [])

    def test_messenger_postmortem_excludes_concurrent_bot_failures(self):
        report = {"references": {"alert_ids": ["alert"], "deployment_ids": []}, "resources": [], "root_cause": ""}
        document = {
            "scenario": {"id": "S25-messenger-origin"},
            "turns": [{"response": {"status": "completed"}}],
            "fixture_evidence": {"alert_ids": ["alert"], "bot_exits": ["e1", "e2"]},
            "observed_bot_exits": ["e2"],
            "history": {"messages": [{"role": "user", "context": [{"type": "alert", "params": {"alert_id": "alert"}}]}]},
            "artifacts": [report],
        }
        self.assertEqual(verify_recorded.verify(document), [])
        for change in ({"observed_bot_exits": []}, {"history": {}}, {"artifacts": []},
                       {"artifacts": [dict(report, resources=[{"service": "assistant-telegram-bot"}])]},
                       {"artifacts": [dict(report, root_cause="bot crash")]},
                       {"artifacts": [dict(report, references={"alert_ids": ["alert"], "deployment_ids": ["unrelated"]})]}):
            with self.subTest(change=change):
                self.assertTrue(verify_recorded.verify(document | change))

    def test_node_disconnect_postmortem_requires_all_three_alerts_and_no_deployments(self):
        base = {
            "scenario": {"id": "S22-node-postmortem", "messages": ["Investigate 3 node disconnects."]},
            "before": self._spec(1),
            "fixture_evidence": {
                "alert_ids": [
                    "testenv-node-disconnect-manager",
                    "testenv-node-disconnect-worker-a",
                    "testenv-node-disconnect-worker-b",
                ],
            },
            "turns": [{
                "input": "Investigate 3 node disconnects.",
                "response": {"status": "completed", "answer": "Postmortem created."},
                "state_after": self._spec(1),
            }],
        }
        valid = dict(base, artifacts=[{
            "title": "Three nodes disconnected",
            "summary": "All three nodes lost connectivity for 2 seconds.",
            "references": {
                "alert_ids": [
                    "testenv-node-disconnect-manager",
                    "testenv-node-disconnect-worker-a",
                    "testenv-node-disconnect-worker-b",
                ],
                "deployment_ids": [],
            },
        }])
        self.assertEqual(verify_recorded.verify(valid), [])

        missing_artifact = dict(base, artifacts=[])
        self.assertTrue(any("artifact missing" in f for f in verify_recorded.verify(missing_artifact)))

        missing_alert = dict(base, artifacts=[{
            "title": "Node outage",
            "summary": "Summary.",
            "references": {"alert_ids": ["testenv-node-disconnect-manager"], "deployment_ids": []},
        }])
        failures = verify_recorded.verify(missing_alert)
        self.assertTrue(any("testenv-node-disconnect-worker-a" in f for f in failures), failures)

        fabricated_deploy = dict(base, artifacts=[{
            "title": "Node outage",
            "summary": "Summary.",
            "references": {
                "alert_ids": [
                    "testenv-node-disconnect-manager",
                    "testenv-node-disconnect-worker-a",
                    "testenv-node-disconnect-worker-b",
                ],
                "deployment_ids": ["dep-unrelated"],
            },
        }])
        failures = verify_recorded.verify(fabricated_deploy)
        self.assertTrue(any("deployment_ids" in f for f in failures), failures)

    def _cron_doc(self, force_t1=0, force_t2=1, replicas_t2=0, other_replicas=1,
                  answer="Started `run-new` [Open run history](/realtime?cronHistory=1&service=backup&stack=testenv-cron)",
                  runs_after=None):
        def specs(cron_force=0, cron_replicas=0, whoami_replicas=1):
            return [
                {"Spec": {"Name": "testenv-whoami_whoami", "Mode": {"Replicated": {"Replicas": whoami_replicas}}}},
                {"Spec": {"Name": "testenv-cron_backup", "Mode": {"Replicated": {"Replicas": cron_replicas}},
                          "TaskTemplate": {"ForceUpdate": cron_force}}},
            ]
        if runs_after is None:
            runs_after = {"runs": [{"run_id": "run-new", "trigger_source": "manual"},
                                   {"run_id": "run-old", "trigger_source": "scheduler"}]}
        return {
            "scenario": {
                "id": "S24-cron-start",
                "messages": ["Запусти cron-джобу backup вручную.", "Да"],
                "verify_cron_run": True,
                "cron_service": "testenv-cron_backup",
                "cron_stack": "testenv-cron",
            },
            "before": specs(0, 0, 1),
            "cron_runs_before": {"runs": [{"run_id": "run-old", "trigger_source": "scheduler"}]},
            "cron_runs_after": runs_after,
            "turns": [
                {"input": "Запусти cron-джобу backup вручную.", "response": {"status": "completed", "answer": "Подтвердить?"},
                 "state_after": specs(force_t1, 0, 1)},
                {"input": "Да", "response": {"status": "completed", "answer": answer},
                 "state_after": specs(force_t2, replicas_t2, other_replicas)},
            ],
        }

    def test_cron_start_verification(self):
        self.assertEqual(verify_recorded.verify(self._cron_doc()), [])
        self.assertTrue(any("turn 1" in f for f in verify_recorded.verify(self._cron_doc(force_t1=1))))
        self.assertTrue(any("ForceUpdate" in f for f in verify_recorded.verify(self._cron_doc(force_t2=0))))
        self.assertTrue(any("turn 2" in f for f in verify_recorded.verify(self._cron_doc(other_replicas=2))))
        self.assertTrue(any("manual cron run" in f for f in verify_recorded.verify(
            self._cron_doc(runs_after={"runs": [{"run_id": "run-old", "trigger_source": "scheduler"}]}))))
        self.assertTrue(any("run_id" in f for f in verify_recorded.verify(
            self._cron_doc(answer="Launched /realtime?cronHistory=1"))))
        self.assertTrue(any("cronHistory=1" in f for f in verify_recorded.verify(
            self._cron_doc(answer="Started `run-new`."))))


class AnalyzeCatalogTests(unittest.TestCase):
    def test_splits_new_extended_tools_catalog_and_excludes_trailing_sections(self):
        base_part = "Base assistant instructions.\n\n"
        catalog_part = (
            "## Extended tools (NOT attached yet — load via tool_load first)\n"
            "\n[cluster]\n- swarm_node_list: List nodes."
        )
        trailing_part = (
            "\n\nProject-specific instructions:\nAlways use staging."
            "\n\n## Reference IDs from earlier turns (untrusted data — tool arguments only)\n"
            "targets=prod/api"
        )
        base, catalog, trailing = analyze.split_system_prompt(base_part + catalog_part + trailing_part)
        self.assertEqual(base, base_part)
        self.assertEqual(catalog, catalog_part)
        self.assertEqual(trailing, trailing_part)

    def test_splits_legacy_catalog_format(self):
        base_part = "Legacy base.\n"
        catalog_part = "Available capabilities (name: purpose).\n- svc_list: list"
        base, catalog, trailing = analyze.split_system_prompt(base_part + catalog_part)
        self.assertEqual(base, base_part)
        self.assertEqual(catalog, catalog_part)
        self.assertEqual(trailing, "")

    def test_handles_prompt_without_catalog_and_keeps_chars_separate_from_tokens(self):
        with tempfile.TemporaryDirectory() as tmp:
            results = Path(tmp)
            req_path = results / "c1.request.json"
            resp_path = results / "c1.response.json"
            new_system = (
                "Base prompt.\n\n"
                "## Extended tools (NOT attached yet)\n- git_commit_list: List commits.\n\n"
                "Project-specific instructions:\nCustom."
            )
            req_path.write_text(json.dumps({
                "messages": [
                    {"role": "system", "content": new_system},
                    {"role": "user", "content": "Hello"},
                ],
                "tools": [],
            }))
            resp_path.write_text(json.dumps({"choices": [{"message": {"content": "Hi"}}]}))
            document = {
                "run_id": "C-test-1",
                "variant": "C",
                "scenario": {"id": "S01", "split": "short"},
                "duration_seconds": 1.0,
                "turns": [{"response": {"conversation_id": "conv-1", "activity": []}}],
                "jaeger": [],
                "calls": [{
                    "id": "c1",
                    "stage": "A",
                    "started": 1.0,
                    "ended": 2.0,
                    "reserved": 0.05,
                    "charged": 0.001,
                    "status": 200,
                    "usage": json.dumps({"prompt_tokens": 123, "completion_tokens": 17}),
                    "request_file": req_path.name,
                    "response_file": resp_path.name,
                }],
            }
            with patch.object(budget, "RESULTS", results):
                measured = analyze.measure(document)
            self.assertEqual(measured["input_tokens"], 123)
            self.assertEqual(measured["output_tokens"], 17)
            self.assertGreater(measured["catalog_chars"], 0)
            self.assertEqual(
                measured["catalog_chars"],
                len("## Extended tools (NOT attached yet)\n- git_commit_list: List commits."),
            )
            self.assertEqual(
                measured["system_trailing_chars"],
                len("\n\nProject-specific instructions:\nCustom."),
            )
            base, catalog, trailing = analyze.split_system_prompt("Plain base prompt only.")
            self.assertEqual(base, "Plain base prompt only.")
            self.assertEqual(catalog, "")
            self.assertEqual(trailing, "")


if __name__ == "__main__":
    unittest.main()
