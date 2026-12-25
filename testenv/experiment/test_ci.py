"""Offline checks for the manual assistant workflow."""
import contextlib
import io
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import call, patch

import budget
import ci


class LiveWorkflowTests(unittest.TestCase):
    def setUp(self):
        self.scenarios = json.loads((budget.ROOT / "scenarios-short.json").read_text())
        self.summary = io.StringIO()
        self.enterContext(contextlib.redirect_stdout(None))
        self.enterContext(patch.object(ci.lab, "wait_http_ready"))
        self.fixture = self.enterContext(patch.object(ci.lab, "fixture"))
        self.run = self.enterContext(patch.object(ci.run, "run"))

    def test_runs_manifest_in_order_and_reports_dialogs(self):
        def respond(scenario, variant, stage):
            return dict(scenario=scenario, calls=[dict(status=200)],
                        turns=[dict(input=msg, response=dict(status="completed", answer="</pre>"))
                               for msg in scenario["messages"]])

        self.run.side_effect = respond
        ci.run_suite(self.scenarios[:2], self.summary)
        self.assertEqual(self.run.call_args_list, [call(s, "C", "final") for s in self.scenarios[:2]])
        self.assertEqual(self.fixture.call_args_list, [call("reset-replicas")] * 2)
        self.assertIn("&lt;/pre&gt;", self.summary.getvalue())

    def test_stops_on_first_failed_check_or_upstream_error(self):
        good = dict(turns=[dict(input="hello", response=dict(status="completed"))], calls=[dict(status=200)])
        for failure in (dict(good, turns=[]), dict(good, cleanup_errors=dict(fixture_restore="TimeoutError")),
                        dict(good, calls=[]), dict(good, calls=[dict(status=200), dict(status=429)])):
            with self.subTest(failure=failure):
                self.run.reset_mock()
                self.run.side_effect = [good, failure, good]
                with self.assertRaisesRegex(SystemExit, "S02-find failed"):
                    ci.run_suite(self.scenarios[:3], self.summary)
                self.assertEqual(self.run.call_count, 2)
        self.assertIn("200, 429", self.summary.getvalue())

    def test_runtime_checks_still_require_postmortem(self):
        scenario = next(s for s in self.scenarios if s["id"] == "S09-postmortem")
        result = dict(scenario=scenario, turns=[dict(response=dict(status="completed"))], calls=[dict(status=200)])
        self.assertTrue(any("postmortem" in issue for issue in ci.failures(result)))

    def test_custom_endpoint_model_and_no_retry(self):
        with tempfile.TemporaryDirectory() as temp, patch.multiple(
                budget, RESULTS=Path(temp), DB=Path(temp) / "ledger.sqlite",
                CI_MODEL="custom", SETTINGS=dict(base_url="https://example.invalid/v1/", model="custom",
                                                max_billable_output_tokens=4096),
                RESERVE=0, INPUT_PRICE=0, OUTPUT_PRICE=0):
            secret = Path(temp) / "key"
            secret.write_text("test-key")
            budget.start("scenario", "final", "C")
            payload = dict(model=budget.MODEL_ALIAS, max_tokens=256)
            with patch("urllib.request.build_opener") as opener:
                response = opener.return_value.open.return_value.__enter__.return_value
                response.status, response.read.return_value = 429, b'{"error":"test-key https://example.invalid/v1/"}'
                status, body, _ = budget.invoke(payload, secret)
                self.assertEqual(status, 429)
                self.assertNotIn(b"test-key", body)
                self.assertNotIn(b"example.invalid", body)
                request = opener.return_value.open.call_args.args[0]
                self.assertEqual(request.full_url, "https://example.invalid/v1/chat/completions")
                self.assertEqual(request.get_header("Authorization"), "Bearer test-key")
                self.assertEqual(json.loads(request.data), dict(payload, model="custom"))
                with self.assertRaisesRegex(ValueError, "no active scenario lease"):
                    budget.invoke(payload, secret)
                opener.return_value.open.assert_called_once()
