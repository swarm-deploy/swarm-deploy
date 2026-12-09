"""No network calls: exercise durable reservation and hard limits."""
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch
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


if __name__ == "__main__":
    unittest.main()
