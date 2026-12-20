import base64
import hashlib
import unittest

from task_memory import checked_bytes, freeze_matches


class TaskMemoryEvidenceTest(unittest.TestCase):
    def test_projects_match_exact_revision_content_and_source_turn(self):
        record = {"id": "memory", "revision": 2, "content": "corrected", "sourceTurnId": "turn-2"}
        entry = {"memoryId": "memory", "revision": 2, "content": "corrected",
                 "sourceUri": "conversation:conversation/turn:turn-2"}
        self.assertTrue(freeze_matches(record, entry))
        for key, value in (("revision", 1), ("memoryId", "other"), ("content", "old"),
                           ("sourceUri", "conversation:turn-2/turn:turn-1")):
            with self.subTest(key=key):
                self.assertFalse(freeze_matches(record, {**entry, key: value}))

    def test_artifact_requires_complete_bytes_and_all_digests(self):
        raw = b"only-in-memory"
        digest = hashlib.sha256(raw).hexdigest()
        reference = {"name": "proof.txt", "sha256": digest}
        listed = {"digest": digest}
        response = {"dataBase64": base64.b64encode(raw).decode(), "digest": digest, "done": True}
        self.assertEqual(checked_bytes(reference, listed, response), raw)
        with self.assertRaises(RuntimeError):
            checked_bytes(reference, listed, {**response, "done": False})
        with self.assertRaises(RuntimeError):
            checked_bytes(reference, {"digest": "different"}, response)
        with self.assertRaises(RuntimeError):
            checked_bytes(reference, listed, {**response, "dataBase64": "YQ=="})


if __name__ == "__main__":
    unittest.main()
