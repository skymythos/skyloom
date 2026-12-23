package consolestate

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/notification"
)

type checkpoint struct {
	UserID      string            `json:"u"`
	WorkspaceID string            `json:"w"`
	Epoch       string            `json:"e"`
	Versions    map[string]string `json:"v"`
}

var errCheckpoint = errors.New("invalid state checkpoint")

// decodeCheckpoint 只解码恢复提示，不赋予权限；例如另一个用户的合法游标会触发全范围对账。
func decodeCheckpoint(raw string) (*checkpoint, error) {
	if raw == "" {
		return nil, nil
	}
	if len(raw) > 8192 {
		return nil, errCheckpoint
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return nil, errCheckpoint
	}
	var value checkpoint
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&value) != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errCheckpoint
	}
	if !validCheckpoint(value) {
		return nil, errCheckpoint
	}
	return &value, nil
}

func validCheckpoint(value checkpoint) bool {
	if value.UserID == "" || value.WorkspaceID == "" || value.Epoch == "" || len(value.Versions) > 16 {
		return false
	}
	for topic, version := range value.Versions {
		if topic == "" || len(topic) > 100 || !decimal(version) {
			return false
		}
	}
	return true
}

func decimal(value string) bool {
	if value == "" || len(value) > 20 {
		return false
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func encodeCheckpoint(scope notification.Scope, value notification.Snapshot) string {
	data, _ := json.Marshal(checkpoint{scope.UserID, scope.WorkspaceID, value.Epoch, value.Versions})
	return base64.RawURLEncoding.EncodeToString(data)
}

func changedTopics(previous *checkpoint, scope notification.Scope, value notification.Snapshot) []string {
	all := previous == nil || previous.UserID != scope.UserID || previous.WorkspaceID != scope.WorkspaceID || previous.Epoch != value.Epoch
	topics := make([]string, 0, len(value.Versions))
	for topic, version := range value.Versions {
		if all || previous.Versions[topic] != version {
			topics = append(topics, topic)
		}
	}
	return topics
}
