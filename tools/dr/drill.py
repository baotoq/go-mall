#!/usr/bin/env python3
"""Go Mall DR rehearsal. Never accepts a database connection or contacts a broker."""

import argparse
from hashlib import sha256
import json
import os
import re
from pathlib import Path
import shlex
import shutil
import socket
import secrets
import subprocess
import sys
import tempfile
import time
from uuid import UUID

ORDER_ID = "11111111-1111-4111-8111-111111111111"
PAYMENT_ID = "22222222-2222-4222-8222-222222222222"
WORKFLOW_ID = "33333333-3333-4333-8333-333333333333"
EVENT_ID = ORDER_ID + ":order-confirmed"
TOPIC = "order.confirmed"
CONSUMER = "dr-local-shipping"
CLAIM_ID = "tx:" + sha256(f"{CONSUMER}\0{TOPIC}\0{EVENT_ID}".encode()).hexdigest()
DB = "gomall_dr"
TARGET = "gomall_dr_before_cutoff"
BINARIES = ("initdb", "pg_ctl", "psql", "createdb", "pg_basebackup", "pg_verifybackup")


def clean_env(env):
    """Drop libpq input, including service files, DSNs, host and credential overrides."""
    return {name: value for name, value in env.items() if not name.startswith("PG")}


def saga_action(order, payment, provider, history):
    """Classify operator-supplied evidence. The result is never execution approval."""
    if order in ("PAID", "SHIPPED", "DELIVERED") or payment in ("COMPLETED", "REFUNDED") or provider in ("SUCCEEDED", "REFUNDED"):
        return "RECONCILE_PIVOT"
    if order == "PAYMENT_RECONCILIATION" or payment == "PENDING" or provider in ("UNKNOWN", "PENDING"):
        return "RECONCILE_PROVIDER"
    if history == "TERMINAL" or order == "CANCELLED":
        return "DO_NOT_RERUN_TERMINAL"
    if order == "PENDING" and payment == "NONE" and provider == "NOT_SUBMITTED" and history == "BEFORE_PAYMENT":
        return "RESUME_EXISTING_HISTORY_ONLY"
    return "MANUAL_RECONCILIATION"


def replay_action(topic, consumer, downstream):
    """Require exact durable evidence. No topic permits automatic replay."""
    if consumer == "APPLIED" or downstream == "APPLIED":
        return "ALREADY_APPLIED_DO_NOT_REPLAY"
    if topic in ("payment.requested", "refund.requested", "order.confirmed"):
        return "RECONCILE_SIDE_EFFECT_WITH_OWNER"
    if consumer != "NOT_APPLIED" or downstream != "NOT_APPLIED":
        return "MANUAL_RECONCILIATION"
    return "REVIEW_ORIGINAL_ID_REDELIVERY"


class Tools:
    def __init__(self, folder=None):
        self.env = clean_env(os.environ)
        self.bins = {}
        for name in BINARIES:
            exe = Path(folder) / name if folder else shutil.which(name)
            if not exe or not os.access(exe, os.X_OK):
                raise RuntimeError(f"{name} is unavailable; supply PostgreSQL 17 binaries with --pg-bin")
            self.bins[name] = str(Path(exe).resolve())

    def run(self, name, *args, timeout=35):
        proc = subprocess.run(
            [self.bins[name], *map(str, args)],
            text=True, env=self.env, capture_output=True, timeout=timeout, check=False,
        )
        if proc.returncode:
            detail = (proc.stderr or proc.stdout).strip()
            raise RuntimeError(f"{name} failed: {detail[-1800:]}")
        return proc.stdout.strip()


class Cluster:
    def __init__(self, tools, root, name):
        self.tools = tools
        self.data = root / (name + "-data")
        self.port = 0
        self.log = root / (name + ".log")

    def init(self, password):
        password_file = self.data.parent / "password"
        fd = os.open(password_file, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        try:
            with os.fdopen(fd, "w", encoding="ascii") as f:
                f.write(password + "\n")
            self.tools.run("initdb", "-D", self.data, "-U", DB, "--auth-local=reject",
                           "--auth-host=scram-sha-256", "--pwfile", password_file,
                           "--no-locale", "--encoding=UTF8")
        finally:
            password_file.unlink(missing_ok=True)

    def configure(self, lines):
        with (self.data / "postgresql.conf").open("a", encoding="utf-8") as f:
            f.write("\n" + "\n".join(lines) + "\n")

    def start(self):
        # Cluster roots are generated in a private temporary directory; never accept listeners,
        # database names, config paths or libpq arguments from the caller.
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as reserve:
            reserve.bind(("127.0.0.1", 0))
            self.port = reserve.getsockname()[1]
        opts = f"-c listen_addresses=127.0.0.1 -c unix_socket_directories= -p {self.port}"
        try:
            self.tools.run("pg_ctl", "-D", self.data, "-l", self.log, "-o", opts, "-t", "25", "-w", "start")
        except RuntimeError as err:
            detail = self.log.read_text(encoding="utf-8")[-1800:] if self.log.exists() else ""
            raise RuntimeError(f"{err}\n{detail}") from err

    def stop(self):
        if (self.data / "postmaster.pid").is_file():
            self.tools.run("pg_ctl", "-D", self.data, "-t", "10", "-w", "stop", "-m", "fast", timeout=12)

    def conn(self):
        return ["-h", "127.0.0.1", "-p", str(self.port), "-U", DB]

    def sql(self, statement):
        return self.tools.run(
            "psql", *self.conn(), "--no-psqlrc", "-w", "-XAtq", "-v", "ON_ERROR_STOP=1",
            "-d", DB, "-c", statement, timeout=10,
        )


SETUP_SQL = """
CREATE TABLE orders (id uuid PRIMARY KEY, status text NOT NULL, payment_id uuid NOT NULL,
  workflow_instance_id uuid UNIQUE NOT NULL);
CREATE TABLE payments (id uuid PRIMARY KEY, order_id uuid NOT NULL, status text NOT NULL);
CREATE TABLE outbox_messages (id text PRIMARY KEY, topic text NOT NULL, payload text NOT NULL,
  headers text NOT NULL, processed_at timestamptz);
CREATE TABLE inbox_states (message_id varchar(255) PRIMARY KEY, consumer_id text NOT NULL,
  topic text NOT NULL, processed_at timestamptz NOT NULL);
CREATE TABLE delivery_effects (order_id uuid PRIMARY KEY, fulfillment_count integer NOT NULL);
CREATE TABLE after_cutoff (marker text PRIMARY KEY);
"""

SEED_SQL = f"""
BEGIN;
INSERT INTO orders VALUES ('{ORDER_ID}', 'PAID', '{PAYMENT_ID}', '{WORKFLOW_ID}');
INSERT INTO payments VALUES ('{PAYMENT_ID}', '{ORDER_ID}', 'COMPLETED');
INSERT INTO outbox_messages VALUES ('{EVENT_ID}', '{TOPIC}',
  '{{"order_id":"{ORDER_ID}","user_id":"synthetic","currency":"USD","total_cents":3300}}',
  '{{}}', now());
COMMIT;
"""

REPLAY_SQL = f"""
BEGIN;
WITH delivered AS (
 SELECT id, topic, payload::jsonb->>'order_id' AS order_id
 FROM outbox_messages
 WHERE id='{EVENT_ID}' AND topic='{TOPIC}' AND payload::jsonb->>'order_id'='{ORDER_ID}'
), accepted AS (
 INSERT INTO inbox_states(message_id,consumer_id,topic,processed_at)
 SELECT '{CLAIM_ID}', '{CONSUMER}', topic, now() FROM delivered
 ON CONFLICT(message_id) DO NOTHING RETURNING 1
)
INSERT INTO delivery_effects(order_id,fulfillment_count)
 SELECT '{ORDER_ID}', 1 FROM accepted
 ON CONFLICT(order_id) DO UPDATE SET fulfillment_count=delivery_effects.fulfillment_count+1;
COMMIT;
"""


def wait_for(predicate, detail, timeout=22):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if predicate():
            return
        time.sleep(0.15)
    raise RuntimeError(detail)


def require(test, detail):
    if not test:
        raise RuntimeError(detail)


def execute(folder):
    started = time.monotonic()
    tools = Tools(folder)
    scratch = Path(tempfile.gettempdir()).resolve()
    # This path is embedded in a PostgreSQL command interpreted by a shell.
    # Accept only literal path components and create a new private child.
    if not re.fullmatch(r"/[A-Za-z0-9_./-]+", str(scratch)):
        raise RuntimeError("use a local temporary directory with simple path components")
    with tempfile.TemporaryDirectory(prefix="gomall-dr-", dir=scratch) as parent:
        root = Path(parent)
        archive = root / "wal"
        archive.mkdir(mode=0o700)
        password = secrets.token_hex(24)
        tools.env.update({"PGPASSWORD":password, "PGSSLMODE":"disable", "PGCONNECT_TIMEOUT":"4"})
        source, restored = Cluster(tools, root, "source"), Cluster(tools, root, "target")
        try:
            source.init(password)
            source.configure([
                "wal_level = replica",
                "max_wal_senders = 3",
                "archive_mode = on",
                f"archive_command = 'cp %p {archive}/%f.tmp && mv {archive}/%f.tmp {archive}/%f'",
                "archive_timeout = 1",
            ])
            source.start()
            tools.run("createdb", *source.conn(), "-w", DB)
            source.sql(SETUP_SQL)
            tools.run("pg_basebackup", *source.conn(), "--no-password", "--checkpoint=fast", "-D", restored.data, "-X", "stream")
            tools.run("pg_verifybackup", restored.data)
            source.sql(SEED_SQL)
            target_wal = source.sql(f"SELECT pg_walfile_name(pg_create_restore_point('{TARGET}'))")
            require(len(target_wal) == 24, "invalid WAL segment metadata")
            source.sql("INSERT INTO after_cutoff VALUES ('after restore point')")
            require(source.sql("SELECT count(*) FROM after_cutoff") == "1", "cutoff assertion fixture missing")
            source.sql("SELECT pg_switch_wal()")
            wait_for(lambda: (archive / target_wal).is_file(), "target WAL segment did not archive")
            # Force real target recovery from the archived WAL, not local WAL on
            # the backup. pg_verifybackup above verifies the original base first.
            for entry in (restored.data / "pg_wal").iterdir():
                if len(entry.name) == 24 and entry.is_file():
                    entry.unlink()
            (restored.data / "recovery.signal").touch()
            restored.configure([
                "archive_mode = off",
                "archive_command = ''",
                f"restore_command = 'cp {shlex.quote(str(archive))}/%f %p'",
                f"recovery_target_name = '{TARGET}'",
                "recovery_target_action = 'promote'",
                "recovery_target_timeline = 'current'",
            ])
            restore_started = time.monotonic()
            restored.start()
            wait_for(lambda: restored.sql("SELECT pg_is_in_recovery()") == "f", "restore did not finish")
            require(restored.sql("SELECT count(*) FROM after_cutoff") == "0", "restored DB includes post-target data")
            evidence = restored.sql(f"""
                SELECT o.status || '|' || p.status || '|' || o.workflow_instance_id::text
                FROM orders o JOIN payments p ON p.id=o.payment_id AND p.order_id=o.id
                WHERE o.id='{ORDER_ID}' AND p.id='{PAYMENT_ID}'""")
            require(evidence == f"PAID|COMPLETED|{WORKFLOW_ID}", "restored paid pivot or stable IDs missing")
            require(restored.sql(f"SELECT id FROM outbox_messages WHERE id='{EVENT_ID}'") == EVENT_ID,
                    "stable outbox ID missing")
            # The downstream receiver shares a durable transactional inbox with
            # its fixture mutation. No app or broker/network traffic is sent.
            restored.sql(REPLAY_SQL)
            restored.sql(REPLAY_SQL)
            require(restored.sql("SELECT count(*) FROM inbox_states") == "1", "duplicate consumer inbox mutation")
            require(restored.sql("SELECT sum(fulfillment_count) FROM delivery_effects") == "1", "duplicate downstream effect")
            require(saga_action("PAID", "COMPLETED", "UNKNOWN", "MISSING") == "RECONCILE_PIVOT",
                    "paid workflow permitted automatic rerun")
            print(json.dumps({
                "restore": "PASS",
                "pitr_cutoff": "PASS",
                "outbox_replays": 2,
                "consumer_effects": 1,
                "stable_message_id": EVENT_ID,
                "paid_saga": "RECONCILE_PIVOT",
                "restore_to_verified_seconds": round(time.monotonic() - restore_started, 2),
                "drill_seconds": round(time.monotonic() - started, 2),
            }, indent=2))
        finally:
            try:
                restored.stop()
            finally:
                source.stop()


def main(argv=None):
    args = argparse.ArgumentParser(description=__doc__)
    sub = args.add_subparsers(dest="command", required=True)
    drill = sub.add_parser("drill", help="isolated local PITR and duplicate replay rehearsal")
    drill.add_argument("--execute-local", action="store_true", help="create two password-authenticated loopback-only PostgreSQL clusters")
    drill.add_argument("--pg-bin", help="directory containing the installed PostgreSQL 17 programs")
    inspect = sub.add_parser("saga-plan", help="classify already reconciled evidence; never starts a workflow")
    inspect.add_argument("--order-id", type=UUID, required=True)
    inspect.add_argument("--workflow-id", type=UUID, required=True)
    inspect.add_argument("--order-state", choices=("PENDING", "PAID", "SHIPPED", "DELIVERED", "CANCELLED", "PAYMENT_RECONCILIATION"), required=True)
    inspect.add_argument("--payment-state", choices=("NONE", "PENDING", "COMPLETED", "FAILED", "REFUNDED"), required=True)
    inspect.add_argument("--provider", choices=("UNKNOWN", "NOT_SUBMITTED", "PENDING", "SUCCEEDED", "FAILED", "REFUNDED"), required=True)
    inspect.add_argument("--history", choices=("MISSING", "BEFORE_PAYMENT", "AFTER_PAYMENT", "TERMINAL"), required=True)
    replay = sub.add_parser("replay-plan", help="classify a retained event without connecting or publishing")
    replay.add_argument("--message-id", required=True)
    replay.add_argument("--topic", required=True)
    replay.add_argument("--consumer-inbox", choices=("APPLIED","NOT_APPLIED","UNKNOWN"), required=True)
    replay.add_argument("--downstream-effect", choices=("APPLIED","NOT_APPLIED","UNKNOWN"), required=True)
    cfg = args.parse_args(argv)
    if cfg.command == "replay-plan":
        if not all(re.fullmatch(r"[A-Za-z0-9._:-]{1,255}", s) for s in (cfg.topic,cfg.message_id)):
            replay.error("topic and message ID must be 1-255 plain identifier characters")
        print(json.dumps({
            "message_id":cfg.message_id, "topic":cfg.topic, "read_only":True,
            "decision":replay_action(cfg.topic,cfg.consumer_inbox,cfg.downstream_effect),
        }))
    elif cfg.command == "saga-plan":
        print(json.dumps({
            "order_id": str(cfg.order_id), "workflow_id": str(cfg.workflow_id), "read_only": True,
            "decision": saga_action(cfg.order_state, cfg.payment_state, cfg.provider, cfg.history),
        }))
    elif not cfg.execute_local:
        print("DRY RUN: no connections or changes. --execute-local creates temporary clusters, verifies PITR, and replays one synthetic event twice.")
    else:
        try:
            execute(cfg.pg_bin)
        except (OSError, RuntimeError, subprocess.TimeoutExpired) as exc:
            print(f"DR drill failed: {exc}", file=sys.stderr)
            return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
