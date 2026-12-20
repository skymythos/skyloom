"""验收断言必须识别缺失工具、伪造引用和假撤权成功。"""

import copy
import unittest

from context7_agent import call_named, verify_blocked_run, verify_document_run, verify_hidden_run


class Context7EvidenceTest(unittest.TestCase):
    def setUp(self):
        self.source = "https://github.com/reactjs/react.dev/blob/main/src/content/reference/react/useEffect.md"
        self.run = {"status": "succeeded", "nodes": [{
            "usage": {"inputTokens": 100},
            "output": {"libraryId": "/reactjs/react.dev", "sourceUrl": self.source,
                       "docsVerified": True, "result": "Run cleanup before setup and on unmount."},
        }]}
        self.calls = [
            {"name": "mcp__context7__resolve-library-id", "sequence": 1, "status": "completed",
             "input": {"text": "React"}, "output": {"text": "/reactjs/react.dev"}},
            {"name": "mcp__context7__query-docs", "sequence": 2, "status": "completed",
             "input": {"text": "/reactjs/react.dev"},
             "output": {"text": "Source: " + self.source + "\nuseEffect cleanup"}},
        ]

    def test_actual_document_and_source(self):
        self.assertEqual(verify_document_run(self.run, self.calls)["sourceUrl"], self.source)

    def test_runtime_tool_names_require_exact_context7_identity(self):
        for prefix in ("mcp__context7__", "mcp.context7.", "mcp_context7_"):
            with self.subTest(prefix=prefix):
                calls = copy.deepcopy(self.calls)
                calls[0]["name"] = prefix + "resolve-library-id"
                calls[1]["name"] = prefix + "query-docs"
                verify_document_run(self.run, calls)
        self.assertEqual(call_named([{"name": "mcp.context7-other.query-docs"},
                                    {"name": "mcp_other_query-docs"}], "query-docs"), [])

    def test_unsubstantiated_document_evidence(self):
        for field, value in (("sourceUrl", "https://react.dev/invented"),
                             ("libraryId", "/invented/react"), ("docsVerified", False)):
            with self.subTest(field=field), self.assertRaises(AssertionError):
                run = copy.deepcopy(self.run)
                run["nodes"][0]["output"][field] = value
                verify_document_run(run, self.calls)

    def test_missing_or_wrong_tool_and_wrong_order(self):
        for mutation in ("missing", "wrong-name", "wrong-order", "failed"):
            calls = copy.deepcopy(self.calls)
            if mutation == "missing":
                calls.pop()
            elif mutation == "wrong-name":
                calls[1]["name"] = "mcp__other__query-docs"
            elif mutation == "wrong-order":
                calls[1]["sequence"] = 0
            else:
                calls[1]["status"] = "failed"
            with self.subTest(mutation=mutation), self.assertRaises(AssertionError):
                verify_document_run(self.run, calls)

    def test_missing_model_usage(self):
        del self.run["nodes"][0]["usage"]
        with self.assertRaisesRegex(AssertionError, "usage"):
            verify_document_run(self.run, self.calls)

    def test_explicit_live_policy_denial(self):
        self.run["nodes"][0]["output"].update(docsVerified=False, sourceUrl="")
        self.calls[1].update(status="failed", output={"text": "tool is not allowed"})
        self.assertEqual(verify_blocked_run(self.run, self.calls, 123)["policyChangedAt"], 123)
        self.assertEqual(verify_blocked_run(self.run, self.calls, 123)["toolStatus"], "failed")
        self.calls[1]["status"] = "completed"
        with self.assertRaises(AssertionError):
            verify_blocked_run(self.run, self.calls, 123)
        self.calls[1]["status"] = "failed"
        for failure in ("network timeout", "mcp_transport_failed", "useEffect cleanup documentation"):
            self.calls[1]["output"]["text"] = failure
            with self.subTest(failure=failure), self.assertRaises(AssertionError):
                verify_blocked_run(self.run, self.calls, 123)
        self.calls[1]["name"] = "mcp_context7_query-docs"
        self.calls[1]["output"]["text"] = "mcp_tool_unavailable"
        self.assertEqual(verify_blocked_run(self.run, self.calls, 123)["toolStatus"], "failed")

    def test_policy_must_change_and_model_must_report_denial(self):
        self.calls[1].update(status="failed", output={"text": "tool disabled"})
        with self.assertRaises(AssertionError):
            verify_blocked_run(self.run, self.calls, None)
        with self.assertRaises(AssertionError):
            verify_blocked_run(self.run, self.calls, 123)

    def test_disabled_tool_hidden_from_new_task(self):
        self.run["nodes"][0]["output"].update(docsVerified=False, sourceUrl="")
        self.assertEqual(verify_hidden_run(self.run, self.calls[:1])["hiddenTool"], "query-docs")
        with self.assertRaises(AssertionError):
            verify_hidden_run(self.run, self.calls)


if __name__ == "__main__":
    unittest.main()
