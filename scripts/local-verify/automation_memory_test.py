import json
import unittest

from automation_memory import RUNTIMES, comparison_passed, request_text, tool_text


class AutomationMemoryEvidenceTest(unittest.TestCase):
    def test_adoption_prompt_leaves_method_to_reviewed_memory(self):
        for _, method in RUNTIMES.values():
            self.assertIn(method, request_text(method))
            self.assertNotIn(method, request_text())
        self.assertIn("source-a01", request_text("diff -u"))
        self.assertNotIn("source-a01", request_text())
        self.assertIn("完整的比较命令和全部选项", request_text())

    def test_accepts_original_comparison_exit_code_before_cleanup(self):
        command = (
            'sort a > left\nsort b > right\ndiff -u left right; status=$?; '
            'echo "COMPARE_EXIT_CODE=$status"; rm left right || true'
        )
        self.assertTrue(comparison_passed(command, "COMPARE_EXIT_CODE=0\n", "diff -u"))
        command = 'sort a > left && sort b > right && comm -3 left right; ec=$? && printf "COMPARE_EXIT_CODE=%d\\n" "$ec"'
        self.assertTrue(comparison_passed(command, "COMPARE_EXIT_CODE=0", "comm -3"))
        command = 'comm -3 left right; echo "COMPARE_EXIT_CODE=$?"'
        self.assertTrue(comparison_passed(command, "COMPARE_EXIT_CODE=0", "comm -3"))

    def test_rejects_masked_status_or_different_ledgers(self):
        for command in ("diff -u left right || true", "diff -u left right | wc -l", "diff -u left right > hidden"):
            with self.subTest(command=command):
                self.assertFalse(comparison_passed(command + '; echo "COMPARE_EXIT_CODE=$?"',
                                                   "COMPARE_EXIT_CODE=0", "diff -u"))
        command = 'diff -u left right; status=$?; echo "COMPARE_EXIT_CODE=${status}"'
        self.assertTrue(comparison_passed(command, "COMPARE_EXIT_CODE=0", "diff -u"))
        self.assertFalse(comparison_passed(command, "COMPARE_EXIT_CODE=1", "diff -u"))
        self.assertFalse(comparison_passed(command, "--- left\n+++ right\n@@ -1 +1 @@\n-a\n+b\nCOMPARE_EXIT_CODE=0",
                                           "diff -u"))
        self.assertFalse(comparison_passed('comm -3 left right; echo "COMPARE_EXIT_CODE=$?"',
                                           "source-a01\nCOMPARE_EXIT_CODE=0", "comm -3"))
        self.assertFalse(comparison_passed("comm -3 left right; echo COMPARE_EXIT_CODE=0",
                                           "COMPARE_EXIT_CODE=0", "comm -3"))
        self.assertFalse(comparison_passed('comm left right; echo "COMPARE_EXIT_CODE=$?"',
                                           "COMPARE_EXIT_CODE=0", "comm -3"))

    def test_reads_shell_evidence_from_three_runtime_envelopes(self):
        command = "comm -3 left right; status=$?"
        output = "COMPARE_EXIT_CODE=0\n"
        for value in (
            output,
            {"structuredContent": {"exit_code": 0, "output": output}},
            {"exit_code": 0, "formatted_output": output},
        ):
            detail = {
                "input": {"text": json.dumps({"input": {"command": command}})},
                "output": {"text": json.dumps({"output": value})},
            }
            self.assertEqual(tool_text(detail, "input"), command)
            self.assertEqual(tool_text(detail, "output"), output)

    def test_checks_only_the_marked_comparison_output(self):
        compare = """diff -u left right; printf 'COMPARE_EXIT_CODE=%d\\n' "$?" """
        command = "cat right; printf 'COMPARE_BEGIN\\n'; " + compare
        prefix = "source-a01\nsource-b02\nCOMPARE_BEGIN\n"
        self.assertTrue(comparison_passed(command, prefix + "COMPARE_EXIT_CODE=0\n", "diff -u"))
        self.assertFalse(comparison_passed(command, prefix + "@@ -1 +1 @@\nCOMPARE_EXIT_CODE=0\n", "diff -u"))
        self.assertFalse(comparison_passed(compare, prefix + "COMPARE_EXIT_CODE=0\n", "diff -u"))


if __name__ == "__main__":
    unittest.main()
