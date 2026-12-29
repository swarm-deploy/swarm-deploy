"""Exercise the runner lifecycle with real budget leases and no external I/O."""
import datetime
import json
import tempfile
import unittest
from contextlib import ExitStack
from pathlib import Path
from unittest.mock import patch

import budget
import run


class RunTests(unittest.TestCase):
    def setUp(self):
        self.stack = ExitStack()
        self.addCleanup(self.stack.close)
        self.root = Path(self.stack.enter_context(tempfile.TemporaryDirectory()))
        self.stack.enter_context(patch.multiple(
            budget, RESULTS=self.root / "results", DB=self.root / "ledger.sqlite"))
        self.stack.enter_context(patch.object(run, "__file__", str(self.root / "run.py")))
        self.stack.enter_context(patch.object(run.subprocess, "check_output", return_value="harness-sha\n"))
        self.stack.enter_context(patch.object(run.time, "sleep"))
        self.fixture = self.stack.enter_context(patch.object(run.lab, "fixture", return_value=None))
        self.snapshot = self.stack.enter_context(patch.object(run, "snapshot", return_value=[]))
        self.tasks = self.stack.enter_context(patch.object(run, "tasks", return_value=[]))
        self.traces = self.stack.enter_context(patch.object(run, "traces", return_value=[]))
        self.request = self.stack.enter_context(patch.object(run, "request", side_effect=self.respond))
        self.scenario = {"id": "runner", "fixture": "journal-stopped", "messages": ["Show alerts"]}
        # A previous unresolved request must survive every runner path.
        budget.start("historical", "smoke", "old")
        self.old_call = budget.reserve()
        budget.stop()

    def respond(self, path, data=None):
        if data is not None:
            budget.reserve()
            return {"conversation_id": "chat", "status": "completed", "answer": "done"}
        return {"turns": []}

    def manifest(self, value):
        (self.root / "bin").mkdir(exist_ok=True)
        (self.root / "bin/C.json").write_text(json.dumps(value))

    def assert_cleaned(self, output):
        self.fixture.assert_any_call("journal-stopped", restore=True)
        with budget.connect() as db:
            self.assertEqual(db.execute("SELECT COUNT(*) FROM lease").fetchone()[0], 0)
            self.assertIsNotNone(db.execute("SELECT id FROM calls WHERE id=?", (self.old_call,)).fetchone())
        saved = json.loads((budget.RESULTS / (output["run_id"] + ".json")).read_text())
        self.assertEqual(saved, output)

    def test_manifest_commit_and_normal_completion(self):
        self.manifest({"source_commit": "application-sha"})
        output = run.run(self.scenario, "C", "smoke")
        self.assertEqual(output["commit"], "application-sha")
        self.assertEqual(output["harness_commit"], "harness-sha")
        self.assertNotIn("runner_error", output)
        self.assertEqual(len(output["turns"]), 1)
        self.assertEqual(len(output["calls"]), 1)
        self.assert_cleaned(output)

    def test_missing_manifest_or_source_commit_falls_back_to_harness(self):
        for manifest in (None, {}, {"source_commit": ""}):
            with self.subTest(manifest=manifest):
                if manifest is not None:
                    self.manifest(manifest)
                output = run.run(self.scenario, "C", "smoke")
                self.assertEqual(output["commit"], "harness-sha")
                self.assertNotIn("runner_error", output)
                self.assert_cleaned(output)

    def test_preparation_failure_after_lease_is_open(self):
        (self.root / "bin").mkdir()
        (self.root / "bin/C.json").write_text("invalid json")
        output = run.run(self.scenario, "C", "smoke")
        self.assertEqual(output["runner_error"], "JSONDecodeError")
        self.request.assert_not_called()
        self.assert_cleaned(output)

    def test_snapshot_and_diagnostics_failures_preserve_primary_error(self):
        self.snapshot.side_effect = LookupError("snapshot failed")
        self.tasks.side_effect = RuntimeError("tasks failed")
        self.traces.side_effect = OSError("traces failed")
        output = run.run(self.scenario, "C", "smoke")
        self.assertEqual(output["runner_error"], "LookupError")
        self.assertEqual(output["cleanup_errors"]["tasks_after"], "RuntimeError")
        self.request.assert_not_called()
        self.assert_cleaned(output)

    def test_dialogue_failure_still_restores_fixture(self):
        self.request.side_effect = ConnectionError("chat failed")
        output = run.run(self.scenario, "C", "smoke")
        self.assertEqual(output["runner_error"], "ConnectionError")
        self.assert_cleaned(output)

    def test_post_message_snapshot_failure_still_closes_lease(self):
        self.snapshot.side_effect = [[], LookupError("snapshot after dialogue failed")]
        output = run.run(self.scenario, "C", "smoke")
        self.assertEqual(output["runner_error"], "LookupError")
        self.assertEqual(len(output["calls"]), 1)
        self.assert_cleaned(output)

    def test_partially_activated_fixture_is_restored_on_setup_failure(self):
        self.fixture.side_effect = [OSError("partially activated"), None]
        output = run.run(self.scenario, "C", "smoke")
        self.assertEqual(output["runner_error"], "OSError")
        self.request.assert_not_called()
        self.assert_cleaned(output)

    def test_fixture_timeout_is_reported_and_restored(self):
        self.fixture.side_effect = [TimeoutError("not ready"), None]
        output = run.run(self.scenario, "C", "smoke")
        self.assertTrue(output["environment_blocked"])
        self.request.assert_not_called()
        self.assert_cleaned(output)

    def test_cleanup_failure_does_not_hide_dialogue_error_or_skip_diagnostics(self):
        self.fixture.side_effect = [None, RuntimeError("restore failed")]
        self.request.side_effect = ConnectionError("chat failed")
        output = run.run(self.scenario, "C", "smoke")
        self.assertEqual(output["runner_error"], "ConnectionError")
        self.assertEqual(output["cleanup_errors"]["fixture_restore"], "RuntimeError")
        self.tasks.assert_called_once()
        self.assert_cleaned(output)

    def test_messenger_scenario_attaches_only_first_turn_and_checks_actual_tool_results(self):
        suite = json.loads(Path(__file__).with_name("scenarios-short.json").read_text())
        scenario = next(s for s in suite if s["id"] == "S25-messenger-origin")
        self.fixture.return_value = {"alert_ids": ["incident"], "bot_exits": ["exit-1", "exit-2"]}
        output = run.run(scenario, "C", "smoke")
        self.assertNotIn("runner_error", output)
        first, followup, _ = self.request.call_args_list
        self.assertEqual(first.args[1]["context"], [{"type": "alert", "params": {"alert_id": "incident"}}])
        self.assertNotIn("context", followup.args[1])
        self.assertEqual(followup.args[1]["conversation_id"], "chat")
        self.fixture.assert_any_call("messenger-bot-exits", restore=True)
        path = budget.RESULTS / "recorded.json"
        path.write_text(json.dumps({"messages": [
            {"role": "user", "content": "exit-1"}, {"role": "tool", "content": '{"id":"exit-2"}'}]}))
        self.assertEqual(run.observed_bot_exits([{"request_file": path.name}], ["exit-1", "exit-2"]), ["exit-2"])

    def test_diagnostics_use_live_moscow_time_and_keep_stack_counts_out_of_chat(self):
        def respond_stacks(path, data=None):
            if path == "/api/v1/stacks":
                return {"stacks": [{"status": {"synced": 3, "out_of_synced": 1}},
                                   {"status": {"synced": 4, "out_of_synced": 0}}]}
            return self.respond(path, data)

        self.request.side_effect = respond_stacks
        suite = json.loads(Path(__file__).with_name("scenarios-diagnostics.json").read_text())
        at = datetime.datetime(2026, 12, 31, 21, 0, 1, tzinfo=datetime.timezone.utc)
        with patch.object(run.time, "time", return_value=at.timestamp()):
            results = {case["id"]: run.run(case, "C", "smoke") for case in suite}
        chats = [call.args[1] for call in self.request.call_args_list if call.args[0] == "/api/v1/assistant/chat"]
        self.assertEqual(len(chats), 6)
        for chat in chats:
            self.assertTrue(chat["read_only"])
            self.assertEqual(set(chat), {"message", "wait_timeout_ms", "read_only"})
        probe = results["diagnostics-stack-request"]
        self.assertIn("1 января в 00:00:01", probe["turns"][0]["input"])
        self.assertEqual(probe["stack_request"]["started"], at.timestamp())
        control = results["diagnostics-stack-inventory"]
        self.assertEqual(control["turns"][0]["input"], control["scenario"]["messages"][0])
        self.assertEqual(control["stack_request"]["stacks"], 2)
        self.assertEqual(control["stack_request"]["synced_services"], 7)
        self.assertEqual(control["stack_request"]["out_of_sync_services"], 1)

    def test_verify_cron_run_captures_before_and_after_runs(self):
        def respond_cron(path, data=None):
            if path.startswith("/api/v1/cron/runs?"):
                if "after_check" in getattr(self, "_cron_calls", []):
                    return {"runs": [{"run_id": "run-2", "trigger_source": "manual"}]}
                self._cron_calls = ["before_check", "after_check"]
                return {"runs": [{"run_id": "run-1", "trigger_source": "scheduler"}]}
            return self.respond(path, data)

        self.request.side_effect = respond_cron
        scenario = {
            "id": "S24-cron-start",
            "verify_cron_run": True,
            "cron_service": "testenv-cron_backup",
            "cron_stack": "testenv-cron",
            "messages": ["Start backup", "Yes"],
        }
        output = run.run(scenario, "C", "smoke")
        self.assertNotIn("runner_error", output)
        self.assertEqual(output["cron_runs_before"]["runs"][0]["run_id"], "run-1")
        self.assertEqual(output["cron_runs_after"]["runs"][0]["run_id"], "run-2")
        self.assertEqual(len(output["calls"]), 2)


if __name__ == "__main__":
    unittest.main()
