import asyncio
import base64
import binascii
import json
import os
import tempfile
import uuid
from dataclasses import dataclass, field
from datetime import datetime, timedelta, timezone
from pathlib import Path

from app.utility.base_service import BaseService


CHANNELS = ("cookie", "session", "jwt", "websocket", "http")
TEST_TIMEOUT = timedelta(seconds=30)
STATE_FILE = Path(__file__).resolve().parents[2] / "data" / "channel_tests.json"


@dataclass
class ChannelTest:
    test_id: str
    channel: str
    expected: str
    status: str = "pending"
    sent_at: datetime | None = None
    received: str | None = None
    rule_id: str | None = None


@dataclass
class TestRun:
    run_id: str
    paw: str
    tests: list[ChannelTest] = field(default_factory=list)
    created_at: datetime = field(default_factory=lambda: datetime.now(timezone.utc))


class ChannelTestService(BaseService):
    def __init__(self, state_file: Path = STATE_FILE):
        self._state_file = Path(state_file)
        self._lock = asyncio.Lock()
        self._runs = self._load()
        self.log = self.add_service("channel_test_svc", self)

    def _load(self) -> dict[str, TestRun]:
        if not self._state_file.exists():
            return {}
        raw = json.loads(self._state_file.read_text(encoding="utf-8"))
        if raw.get("version") != 1 or not isinstance(raw.get("runs"), list):
            raise ValueError("Unsupported channel test state format")
        runs = {}
        for item in raw["runs"]:
            tests = [
                ChannelTest(
                    test_id=t["test_id"],
                    channel=t["channel"],
                    expected=t["expected"],
                    status=t["status"],
                    sent_at=datetime.fromisoformat(t["sent_at"]) if t.get("sent_at") else None,
                    received=t.get("received"),
                    rule_id=t.get("rule_id"),
                )
                for t in item["tests"]
            ]
            run = TestRun(
                run_id=item["run_id"],
                paw=item["paw"],
                tests=tests,
                created_at=datetime.fromisoformat(item["created_at"]),
            )
            runs[run.run_id] = run
        return runs

    def _save(self):
        self._state_file.parent.mkdir(parents=True, exist_ok=True)
        data = {
            "version": 1,
            "runs": [
                {
                    "run_id": run.run_id,
                    "paw": run.paw,
                    "created_at": run.created_at.isoformat(),
                    "tests": [
                        {
                            "test_id": test.test_id,
                            "channel": test.channel,
                            "expected": test.expected,
                            "status": test.status,
                            "sent_at": test.sent_at.isoformat() if test.sent_at else None,
                            "received": test.received,
                            "rule_id": test.rule_id,
                        }
                        for test in run.tests
                    ],
                }
                for run in self._runs.values()
            ],
        }
        payload = json.dumps(data, ensure_ascii=False, indent=2)
        name = None
        try:
            with tempfile.NamedTemporaryFile(
                mode="w", encoding="utf-8", dir=self._state_file.parent,
                prefix=".channel_tests-", suffix=".tmp", delete=False,
            ) as temp:
                name = temp.name
                temp.write(payload)
                temp.flush()
                os.fsync(temp.fileno())
            os.replace(name, self._state_file)
        finally:
            if name and os.path.exists(name):
                os.unlink(name)

    def _expire(self) -> bool:
        now = datetime.now(timezone.utc)
        changed = False
        for run in self._runs.values():
            for test in run.tests:
                if test.status == "sent" and test.sent_at and now - test.sent_at > TEST_TIMEOUT:
                    test.status = "no_response"
                    changed = True
        return changed

    async def start_run(self, paw: str, test_data: str) -> TestRun:
        if not test_data or len(test_data.encode("utf-8")) > 256:
            raise ValueError("Test string must contain 1–256 UTF-8 bytes")
        run_id = uuid.uuid4().hex[:12]
        run = TestRun(
            run_id=run_id,
            paw=paw,
            tests=[
                ChannelTest(
                    test_id=f"{run_id}-{channel}",
                    channel=channel,
                    expected=test_data,
                )
                for channel in CHANNELS
            ],
        )
        async with self._lock:
            self._runs[run_id] = run
            self._save()
        return run

    async def next_test(self, paw: str) -> dict | None:
        async with self._lock:
            changed = self._expire()
            if any(
                test.status == "sent"
                for run in self._runs.values() if run.paw == paw
                for test in run.tests
            ):
                if changed:
                    self._save()
                return None
            for run in self._runs.values():
                if run.paw != paw:
                    continue
                for test in run.tests:
                    if test.channel == "whoami":
                        continue
                    if test.status == "pending":
                        test.status = "sent"
                        test.sent_at = datetime.now(timezone.utc)
                        self._save()
                        return {
                            "run_id": run.run_id,
                            "test_id": test.test_id,
                            "channel": test.channel,
                            "data": base64.b64encode(test.expected.encode("utf-8")).decode("ascii"),
                            "encoding": "base64",
                        }
            if changed:
                self._save()
        return None

    async def receive(self, paw: str, test_id: str, data: str, channel: str) -> bool:
        async with self._lock:
            for run in self._runs.values():
                if run.paw != paw:
                    continue
                for test in run.tests:
                    if test.test_id == test_id and test.channel == channel and test.status in {"sent", "no_response"}:
                        try:
                            decoded = base64.b64decode(data, validate=True).decode("utf-8")
                        except (binascii.Error, UnicodeError, TypeError, ValueError):
                            decoded = None
                        test.received = decoded if decoded is not None else data
                        test.status = "delivered" if decoded == test.expected else "mismatch"
                        self._save()
                        return True
        return False

    async def start_whoami(self, paw: str) -> TestRun:
        run_id = uuid.uuid4().hex[:12]
        run = TestRun(run_id=run_id, paw=paw, tests=[
            ChannelTest(test_id=f"{run_id}-whoami", channel="whoami", expected="whoami")
        ])
        async with self._lock:
            self._runs[run_id] = run
            self._save()
        return run

    async def next_whoami_instruction(self, paw: str):
        from app.objects.secondclass.c_instruction import Instruction

        async with self._lock:
            changed = self._expire()
            for run in self._runs.values():
                if run.paw != paw:
                    continue
                for test in run.tests:
                    if test.channel == "whoami" and test.status == "pending":
                        test.status = "sent"
                        test.sent_at = datetime.now(timezone.utc)
                        self._save()
                        return Instruction(id=test.test_id, command=base64.b64encode(b"whoami").decode("ascii"),
                                           executor="sh", timeout=15)
            if changed:
                self._save()
        return None

    async def receive_whoami(self, paw: str, link_id: str, output: str, success: bool) -> bool:
        async with self._lock:
            for run in self._runs.values():
                if run.paw != paw:
                    continue
                for test in run.tests:
                    if test.channel == "whoami" and test.test_id == link_id and test.status in {"sent", "no_response"}:
                        try:
                            test.received = base64.b64decode(output, validate=True).decode("utf-8").rstrip("\r\n")
                        except (binascii.Error, UnicodeError, TypeError, ValueError):
                            test.received = None
                            success = False
                        if not test.received or len(test.received.encode("utf-8")) > 256:
                            success = False
                        test.status = "delivered" if success else "mismatch"
                        if success:
                            run.tests.extend(
                                ChannelTest(
                                    test_id=f"{run.run_id}-{channel}",
                                    channel=channel,
                                    expected=test.received,
                                )
                                for channel in CHANNELS
                            )
                        self._save()
                        return True
        return False

    async def mark_no_response(self, test_id: str) -> bool:
        async with self._lock:
            for run in self._runs.values():
                for test in run.tests:
                    if test.test_id == test_id and test.status == "sent":
                        test.status = "no_response"
                        self._save()
                        return True
        return False

    async def mark_blocked(self, test_id: str, rule_id: str) -> bool:
        async with self._lock:
            for run in self._runs.values():
                for test in run.tests:
                    if test.test_id == test_id and test.status in {"sent", "no_response"}:
                        test.status = "blocked"
                        test.rule_id = rule_id
                        self._save()
                        return True
        return False

    async def get_run(self, run_id: str) -> TestRun | None:
        async with self._lock:
            if self._expire():
                self._save()
            return self._runs.get(run_id)

    async def list_runs(self) -> list[dict]:
        async with self._lock:
            if self._expire():
                self._save()
            return [
                {
                    "run_id": run.run_id,
                    "paw": run.paw,
                    "created_at": run.created_at.isoformat(),
                    "statuses": {status: sum(t.status == status for t in run.tests)
                                 for status in ("pending", "sent", "delivered", "mismatch", "no_response", "blocked")},
                }
                for run in reversed(list(self._runs.values()))
            ]
