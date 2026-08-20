from __future__ import annotations

import importlib.util
import json
import os
import tempfile
import time
import unittest
from pathlib import Path
from unittest import mock


MODULE_PATH = Path(__file__).with_name("lan-artifact.py")
SPEC = importlib.util.spec_from_file_location("lan_artifact", MODULE_PATH)
assert SPEC and SPEC.loader
lan_artifact = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(lan_artifact)


class GrantTests(unittest.TestCase):
    def setUp(self) -> None:
        self.temporary = tempfile.TemporaryDirectory()
        self.addCleanup(self.temporary.cleanup)
        root = Path(self.temporary.name).resolve()
        self.workspace = root / "workspace"
        self.workspace.mkdir()
        self.exchange = root / "exchange"
        self.exchange.mkdir()
        self.run = self.exchange / "chat_msg_test"
        self.run.mkdir()
        self.outputs = self.run / "outputs"
        self.outputs.mkdir()
        self.grant = self.run / (".artifact-grant-" + "A" * 43 + ".json")
        self.owner_patch = mock.patch.object(lan_artifact, "expected_grant_owner_uid", return_value=None)
        self.root_patch = mock.patch.object(lan_artifact, "EXCHANGE_ROOT", self.exchange)
        self.owner_patch.start()
        self.root_patch.start()
        self.addCleanup(self.owner_patch.stop)
        self.addCleanup(self.root_patch.stop)

    def write_grant(self, *, outputs: Path | None = None, expires: int | None = None) -> None:
        self.grant.write_text(json.dumps({
            "version": 1,
            "outputsDirectory": str(outputs or self.outputs),
            "expiresAtUnix": expires or int(time.time()) + 60,
        }), encoding="utf-8")
        os.chmod(self.grant, 0o640)

    def test_valid_grant_writes_only_to_turn_outputs(self) -> None:
        self.write_grant()
        directory, grant_path = lan_artifact.load_grant(str(self.grant))
        output = lan_artifact.generate_text(directory, {
            "type": "text", "format": "md", "content": "# result",
        })
        lan_artifact.mark_grant(grant_path, "created", output.name)
        self.assertEqual(output.parent, self.outputs)
        self.assertEqual(output.read_text(encoding="utf-8"), "# result")
        marker = json.loads(Path(str(self.grant) + ".used").read_text(encoding="utf-8"))
        self.assertEqual(marker["status"], "created")
        self.assertEqual(marker["artifact"], output.name)

    def test_turn_reference_is_required_for_every_invocation(self) -> None:
        with self.assertRaisesRegex(lan_artifact.ArtifactError, "turn reference.*required"):
            lan_artifact.parse_invocation(["lan-artifact", "spec.json"])
        self.assertEqual(
            lan_artifact.parse_invocation(["lan-artifact", "spec.json", self.run.name]),
            ("spec.json", self.run.name),
        )

    def test_turn_reference_resolves_exactly_one_valid_grant(self) -> None:
        self.write_grant()
        directory, grant_path = lan_artifact.load_turn_grant(self.run.name)
        self.assertEqual(directory, self.outputs)
        self.assertEqual(grant_path, self.grant)

    def test_turn_reference_rejects_paths_and_multiple_grants(self) -> None:
        with self.assertRaisesRegex(lan_artifact.ArtifactError, "turn reference is invalid"):
            lan_artifact.load_turn_grant("../chat_msg_test")
        self.write_grant()
        extra = self.run / (".artifact-grant-" + "B" * 43 + ".json")
        extra.write_text("{}", encoding="utf-8")
        with self.assertRaisesRegex(lan_artifact.ArtifactError, "exactly one grant"):
            lan_artifact.load_turn_grant(self.run.name)

    def test_grant_cannot_redirect_to_another_directory(self) -> None:
        foreign = self.exchange / "chat_msg_other" / "outputs"
        foreign.mkdir(parents=True)
        self.write_grant(outputs=foreign)
        with self.assertRaisesRegex(lan_artifact.ArtifactError, "does not match"):
            lan_artifact.load_grant(str(self.grant))

    def test_expired_grant_is_rejected(self) -> None:
        self.write_grant(expires=int(time.time()) - 1)
        with self.assertRaisesRegex(lan_artifact.ArtifactError, "expired"):
            lan_artifact.load_grant(str(self.grant))

    def test_svg_is_rejected_for_conversation_grant(self) -> None:
        with self.assertRaisesRegex(lan_artifact.ArtifactError, "PNG charts only"):
            lan_artifact.generate_chart(self.outputs, {
                "type": "chart", "chart": "bar", "format": "svg",
                "labels": ["A"], "series": [{"name": "S", "values": [1]}],
            }, allow_svg=False)


if __name__ == "__main__":
    unittest.main()
