"""No network calls: exercise durable reservation and hard limits."""
import tempfile
import json
import unittest
from pathlib import Path
from unittest.mock import MagicMock, patch
import budget


class BudgetTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.paths = patch.multiple(budget, RESULTS=Path(self.temp.name), DB=Path(self.temp.name) / "ledger.sqlite")
        self.paths.start()

    def tearDown(self):
        self.paths.stop()
        self.temp.cleanup()

    def test_no_lease_and_call_count(self):
        with self.assertRaises(ValueError):
            budget.reserve()
        budget.start("bounded", "smoke", "test", max_calls=1)
        budget.reserve()
        with self.assertRaises(ValueError):
            budget.reserve()
        self.assertEqual(budget.summary()[0]["unresolved_usd"], budget.RESERVE)

    def test_unknown_usage_survives_restart_and_caps_next_stage(self):
        budget.start("old", "iterate", "test", max_calls=1)
        call = budget.reserve()
        with budget.connect() as db:
            db.execute("UPDATE calls SET reserved=18 WHERE id=?", (call,))
        budget.stop()
        with self.assertRaises(ValueError):
            budget.start("new", "final", "test", max_calls=1)
        self.assertEqual(sum(row["committed_usd"] for row in budget.summary()), 18)

    def test_configuration_rejects_under_reserved_attempt(self):
        settings = dict(base_url="https://example.invalid/v1", model="test-model",
                        price_verified_at="2026-12-09 test region",
                        max_billable_input_tokens=32768, max_billable_output_tokens=8192)
        with patch.object(budget, "SETTINGS", settings), patch.object(budget, "RESERVE", 0.001):
            with self.assertRaises(ValueError):
                budget.validate_settings()

    def test_inference_options_cannot_change_billing_parameters(self):
        settings = dict(base_url="https://example.invalid/v1", model="test-model",
                        price_verified_at="2026-12-09 test region",
                        max_billable_input_tokens=32768, max_billable_output_tokens=8192,
                        request_options={"n": 2})
        with patch.object(budget, "SETTINGS", settings):
            with self.assertRaises(ValueError):
                budget.validate_settings()

    def test_expired_lease(self):
        budget.start("expired", "smoke", "test")
        with budget.connect() as db:
            db.execute("UPDATE lease SET expires=0")
        with self.assertRaises(ValueError):
            budget.reserve()

    def test_gateway_reserves_before_transport_and_persists_only_alias(self):
        settings = dict(base_url="https://example.invalid/v1", model="private-model-id",
                        price_verified_at="2026-12-09 test region",
                        max_billable_input_tokens=32768, max_billable_output_tokens=8192)
        secret = Path(self.temp.name) / "secret"
        secret.write_text("test-secret-never-persist")
        for usage in ({"prompt_tokens": 100, "completion_tokens": 20}, None):
            with self.subTest(usage=usage):
                budget.start("transport-" + str(usage is None), "smoke", "test", max_calls=1)
                response = MagicMock()
                response.status = 200
                response.read.return_value = json.dumps({"model": "private-model-id", "usage": usage}).encode()
                opener = MagicMock()

                def open_reserved(request, **_):
                    with budget.connect() as db:
                        latest = db.execute("SELECT charged,reserved FROM calls ORDER BY started DESC LIMIT 1").fetchone()
                        self.assertIsNone(latest['charged'])
                        self.assertEqual(latest['reserved'], budget.RESERVE)
                    self.assertEqual(json.loads(request.data)['model'], "private-model-id")
                    manager = MagicMock()
                    manager.__enter__.return_value = response
                    return manager

                opener.open.side_effect = open_reserved
                with patch.object(budget, 'SETTINGS', settings), patch.object(budget.urllib.request, 'build_opener', return_value=opener):
                    _, _, call_id = budget.invoke(dict(model=budget.MODEL_ALIAS, max_tokens=100,
                                                       messages=[dict(role='user', content='test')]), secret)
                opener.open.assert_called_once()
                with budget.connect() as db:
                    row = db.execute('SELECT * FROM calls WHERE id=?', (call_id,)).fetchone()
                    if usage:
                        self.assertAlmostEqual(row['charged'], 100 * budget.INPUT_PRICE + 20 * budget.OUTPUT_PRICE)
                    else:
                        self.assertIsNone(row['charged'])
                for suffix in ('request', 'response'):
                    recorded = (budget.RESULTS / (call_id + '.' + suffix + '.json')).read_text()
                    self.assertNotIn(secret.read_text(), recorded)
                    self.assertNotIn('private-model-id', recorded)

    def test_reasoning_postmortem_4096_tokens_accepted_for_compatible_profile(self):
        settings = dict(base_url="https://example.invalid/v1", model="private-model-id",
                        price_verified_at="2026-12-09 test region",
                        max_billable_input_tokens=32768, max_billable_output_tokens=8192)
        secret = Path(self.temp.name) / "secret"
        secret.write_text("test-secret")
        budget.start("postmortem-reasoning", "smoke", "C", max_calls=1)
        response = MagicMock()
        response.status = 200
        response.read.return_value = json.dumps({
            "model": "private-model-id",
            "usage": {"prompt_tokens": 200, "completion_tokens": 500},
        }).encode()
        opener = MagicMock()
        manager = MagicMock()
        manager.__enter__.return_value = response
        opener.open.return_value = manager
        with patch.object(budget, "SETTINGS", settings), patch.object(budget.urllib.request, "build_opener", return_value=opener):
            budget.validate_reasoning_compatibility("medium")
            status, _, _ = budget.invoke(
                dict(model=budget.MODEL_ALIAS, max_tokens=4096, messages=[dict(role="user", content="postmortem")]),
                secret,
            )
        self.assertEqual(status, 200)
        opener.open.assert_called_once()

    def test_reasoning_compatibility_fails_early_for_low_output_cap(self):
        settings = dict(base_url="https://example.invalid/v1", model="private-model-id",
                        price_verified_at="2026-12-09 test region",
                        max_billable_input_tokens=32768, max_billable_output_tokens=2048)
        with patch.object(budget, "SETTINGS", settings):
            with self.assertRaisesRegex(ValueError, "4096"):
                budget.validate_reasoning_compatibility("medium")
            # Empty reasoningEffort remains compatible with 2048 cap.
            budget.validate_reasoning_compatibility("")


if __name__ == "__main__":
    unittest.main()
