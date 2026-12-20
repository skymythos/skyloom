#!/usr/bin/env python3
"""用实际进程退出码验证 Provider 边界门禁。"""
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

CHECK = Path(__file__).with_name("check-provider-boundaries.py")
MODULE = "github.com/SkyMythos-ai/fusion-harness/"


class ProviderBoundaryTest(unittest.TestCase):
    def check(self, root):
        return subprocess.run([sys.executable, str(CHECK), "--root", str(root)], capture_output=True, text=True)

    def test_boundary_exit_status(self):
        cases = [
            ("providers/cubesandbox/go.mod", "module " + MODULE + "providers/cubesandbox", False),
            ("components/sandbox/providers/agent-sandbox/adapter.go", "package agentsandbox", False),
            ("components/sandbox/go.mod", "module " + MODULE + "components/sandbox", False),
            ("components/sandbox/agent-sandbox/internal/legacypod/adapter.go", "package legacypod", False),
            ("components/sandbox/agent-sandbox/legacy_recovery.go", "package agentsandbox", False),
            ("components/sandbox/legacy/providerapi/v1/compat.go", "package providerv1", False),
            ("components/control-plane/internal/sandbox/control/provider/v1/adapter.go", "package remoteprovider", False),
            ("contracts/proto/fusion/sandbox/v1/sandbox.proto", 'syntax = "proto3";', False),
            ("contracts/gen/go/fusion/sandbox/v1/sandbox.pb.go", "package sandboxv1", False),
            ("contracts/proto/fusion/provider/v1/provider.proto", 'syntax = "proto3";', False),
            ("contracts/gen/go/fusion/provider/v1/provider.pb.go", "package providerv1", False),
            ("contracts/provider/v1/conformance/conformance.go", "package conformance", False),
            ("contracts/provider/v1/protocol.go", "package providerv1", True),
            ("components/control-plane/internal/bootstrap/application/main.go", 'import _ "' + MODULE + 'components/sandbox/agent-sandbox"', True),
            ("components/control-plane/go.mod", "require " + MODULE + "components/sandbox/agent-sandbox v0.0.0", True),
            ("components/control-plane/internal/sandbox/control/service.go", 'import _ "' + MODULE + 'components/sandbox/agent-sandbox"', False),
            ("components/control-plane/internal/bootstrap/application/main.go", 'import _ "' + MODULE + 'components/sandbox/agent-sandbox/internal/kubeworkload"', False),
            ("components/control-plane/main.go", 'import _ "' + MODULE + 'components/sandbox/cubesandbox"', False),
            ("components/control-plane/go.mod", "require " + MODULE + "components/sandbox/opensandbox v0.0.0", False),
            ("components/sandbox/cubesandbox/go.mod", "module " + MODULE + "components/sandbox/cubesandbox", False),
            ("components/sandbox/opensandbox/go.mod", "module " + MODULE + "components/sandbox/opensandbox", False),
            ("contracts/protocol.go", 'import _ "github.com/tencentcloud/CubeSandbox/sdk/go"', False),
            ("libraries/go.mod", "require github.com/alibaba/OpenSandbox/sdk/go v1.0.0", False),
            ("components/sandbox/agent-sandbox/adapter.go", 'import _ "' + MODULE + 'components/sandbox/cubesandbox"', False),
            ("components/sandbox/agent-sandbox/adapter.go", 'import _ "github.com/tencentcloud/CubeSandbox/sdk/go"', False),
            ("components/sandbox/agent-sandbox/go.mod", "require github.com/tencentcloud/CubeSandbox/sdk/go v1.0.0", False),
            ("components/sandbox/agent-sandbox/adapter.go", 'import _ "' + MODULE + 'components/sandbox/agent-sandbox/internal/kubeworkload"', True),
            ("components/control-plane/provider.go", 'import _ "' + MODULE + 'providers/cubesandbox"', False),
        ]
        for name, contents, allowed in cases:
            with self.subTest(path=name, contents=contents), tempfile.TemporaryDirectory() as temporary:
                root = Path(temporary)
                path = root / name
                path.parent.mkdir(parents=True)
                path.write_text(contents + "\n")
                result = self.check(root)
                self.assertEqual(result.returncode == 0, allowed, result.stdout + result.stderr)
                shutil.rmtree(root / Path(name).parts[0])
                repaired = self.check(root)
                self.assertEqual(repaired.returncode, 0, repaired.stdout + repaired.stderr)


if __name__ == "__main__":
    unittest.main()
