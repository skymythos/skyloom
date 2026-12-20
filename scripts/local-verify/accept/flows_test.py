#!/usr/bin/env python3
"""旅程节点必须直接满足 Managed Agent 作者合同，任务、重试与输出不能被角色定义替代。"""

import unittest

import flows


class FlowContractTest(unittest.TestCase):
    def test_node_keeps_task_and_bindings_without_legacy_execution_fields(self):
        ref = {"agentId": "agent", "version": 1}
        node = flows.node("summarize", "摘要", "FUSION_ACCEPT_FAIL_ONCE", ref,
                          after="collect", retries="1", outputs=flows.result_output())
        self.assertEqual(node["managedAgentRef"], ref)
        self.assertEqual(node["task"], "FUSION_ACCEPT_FAIL_ONCE")
        self.assertEqual(node["retries"], "1")
        self.assertEqual(node["inputs"][0]["source"], "worknode:collect:result")
        self.assertEqual(node["outputs"], flows.result_output())
        self.assertFalse({"prompt", "model", "modelMode", "skills", "mcps"} & node.keys())


if __name__ == "__main__":
    unittest.main()
