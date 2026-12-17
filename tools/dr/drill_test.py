import contextlib
import io
import unittest

import drill


class RecoveryTest(unittest.TestCase):
    def test_drill_defaults_to_read_only_plan(self):
        # Arrange and act: nonexistent PostgreSQL installation.
        with contextlib.redirect_stdout(io.StringIO()) as stdout:
            result = drill.main(["drill", "--pg-bin", "/does-not-exist"])
        # Assert
        self.assertEqual(result, 0)
        self.assertIn("DRY RUN", stdout.getvalue())

    def test_rejects_nonlocal_dsn_input(self):
        # Arrange, act, assert: no target/DSN option can change the drill.
        with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
            drill.main(["drill", "--execute-local", "--dsn", "postgres://other.invalid/prod"])

    def test_prunes_inherited_pg_connection_settings(self):
        # Arrange
        inputs = {"PATH":"/usr/bin", "PGHOST":"somewhere", "PGHOSTADDR":"192.0.2.1",
                  "PGSERVICE":"unsafe", "PGDATABASE":"production"}
        # Act
        actual = drill.clean_env(inputs)
        # Assert
        self.assertEqual(actual, {"PATH":"/usr/bin"})

    def test_saga_plan_never_performs_a_charge(self):
        # Arrange
        for vals,want in (
            (("PENDING","PENDING","UNKNOWN","MISSING"),"RECONCILE_PROVIDER"),
            (("PAYMENT_RECONCILIATION","NONE","UNKNOWN","BEFORE_PAYMENT"),"RECONCILE_PROVIDER"),
            (("PENDING","COMPLETED","UNKNOWN","MISSING"),"RECONCILE_PIVOT"),
            (("SHIPPED","NONE","UNKNOWN","MISSING"),"RECONCILE_PIVOT"),
            (("CANCELLED","NONE","NOT_SUBMITTED","TERMINAL"),"DO_NOT_RERUN_TERMINAL"),
            (("PENDING","NONE","NOT_SUBMITTED","BEFORE_PAYMENT"),"RESUME_EXISTING_HISTORY_ONLY"),
            (("PENDING","NONE","NOT_SUBMITTED","MISSING"),"MANUAL_RECONCILIATION"),
        ):
            with self.subTest(vals=vals):
                # Act and assert
                self.assertEqual(drill.saga_action(*vals),want)


    def test_replay_plan_requires_exact_absence_and_no_external_effect(self):
        # Arrange/act/assert: no event is ever automatically republished.
        for vals,want in (
            (("payment.requested","NOT_APPLIED","NOT_APPLIED"),"RECONCILE_SIDE_EFFECT_WITH_OWNER"),
            (("order.confirmed","NOT_APPLIED","NOT_APPLIED"),"RECONCILE_SIDE_EFFECT_WITH_OWNER"),
            (("stock.released","APPLIED","UNKNOWN"),"ALREADY_APPLIED_DO_NOT_REPLAY"),
            (("product.updated","UNKNOWN","NOT_APPLIED"),"MANUAL_RECONCILIATION"),
            (("product.updated","NOT_APPLIED","NOT_APPLIED"),"REVIEW_ORIGINAL_ID_REDELIVERY"),
        ):
            with self.subTest(vals=vals):
                self.assertEqual(drill.replay_action(*vals),want)
