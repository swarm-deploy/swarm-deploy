"""Offline checks for the manual assistant workflow."""
import io
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import budget
import ci


class LiveWorkflowTests(unittest.TestCase):
    def setUp(self):
        self.settings = json.loads((budget.ROOT / "openrouter-free.json").read_text())
        config = patch.multiple(budget, SETTINGS=self.settings, RESERVE=0, INPUT_PRICE=0, OUTPUT_PRICE=0)
        config.start()
        self.addCleanup(config.stop)

    def test_selects_exactly_one_scenario(self):
        self.assertEqual(ci.scenario_by_id("S09-postmortem")["id"], "S09-postmortem")
        for value in ("all", "S01-concept,S09-postmortem", "missing"):
            with self.assertRaises(ValueError):
                ci.scenario_by_id(value)

    def test_zero_budget_rejects_paid_model_or_another_host(self):
        for override in (dict(model="z-ai/glm-5.3"), dict(base_url="https://example.com/api/v1")):
            with patch.dict(self.settings, override), self.assertRaises(ValueError):
                budget.validate_settings()

    def test_catalog_requires_free_pricing_and_capabilities(self):
        entry = dict(id=self.settings["model"], pricing=dict(prompt="0", completion="0"),
                     supported_parameters=["tools", "structured_outputs"])
        for override in (dict(id="other:free"), dict(pricing=dict(prompt="0", completion="1")),
                         dict(pricing=dict(prompt="0", completion="0", request="1")),
                         dict(supported_parameters=["tools"])):
            response = io.BytesIO(json.dumps(dict(data=[entry | override])).encode())
            with patch("urllib.request.urlopen", return_value=response), self.assertRaises(ValueError):
                ci.check_model()

    def test_free_gate_enforces_price_and_call_limit(self):
        with tempfile.TemporaryDirectory() as temp, patch.multiple(
                budget, RESULTS=Path(temp), DB=Path(temp) / "ledger.sqlite"):
            secret = Path(temp) / "key"
            secret.write_text("test-key")
            budget.start("scenario", "final", "C", max_calls=1)
            payload = dict(model=budget.MODEL_ALIAS, max_tokens=256)
            with self.assertRaises(ValueError):
                budget.invoke(dict(payload, models=["paid"]), secret)
            with patch("urllib.request.build_opener") as opener:
                response = opener.return_value.open.return_value.__enter__.return_value
                response.status, response.read.return_value = 200, b"{}"
                budget.invoke(payload, secret)
                sent = json.loads(opener.return_value.open.call_args.args[0].data)
                self.assertEqual(sent["model"], self.settings["model"])
                self.assertEqual(sent["provider"]["max_price"], dict(prompt=0, completion=0, request=0))
                with self.assertRaisesRegex(ValueError, "call limit"):
                    budget.invoke(payload, secret)
                opener.return_value.open.assert_called_once()

    def test_requires_real_response_and_runtime_facts(self):
        result = dict(scenario=ci.scenario_by_id("S01-concept"),
                      turns=[dict(response=dict(status="completed"))])
        for calls in ([], [dict(status=429)], [dict(status=None)]):
            self.assertIn("no successful upstream model call", ci.failures(dict(result, calls=calls)))
        result["calls"] = [dict(status=200)]
        self.assertEqual(ci.failures(result), [])
        result["scenario"] = ci.scenario_by_id("S09-postmortem")
        self.assertTrue(any("postmortem" in issue for issue in ci.failures(result)))
