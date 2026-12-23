package sandbox

import (
	"encoding/json"
	"errors"
)

// UnmarshalJSON 仅在读取存量升级日志时迁移旧 profile 字段。
// 新配置和序列化不再暴露 writer 专属参数；旧 Localhost 身份仍参与 CAS。
func (images *DevelopmentRuntimeImages) UnmarshalJSON(data []byte) error {
	type current DevelopmentRuntimeImages
	var decoded struct {
		current
		LegacyProfile string `json:"writerSeccompProfile"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	legacy := "RuntimeDefault"
	if decoded.LegacyProfile != "" {
		legacy = "Localhost:" + decoded.LegacyProfile
	}
	if decoded.RuntimeIsolationRevision == "" {
		decoded.RuntimeIsolationRevision = legacy
	} else if decoded.LegacyProfile != "" && decoded.RuntimeIsolationRevision != legacy {
		return errors.New("conflicting runtime isolation revisions")
	}
	*images = DevelopmentRuntimeImages(decoded.current)
	return nil
}
