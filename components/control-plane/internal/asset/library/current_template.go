package assetlibrary

import "encoding/json"

// currentTemplateSnapshot 只为无版本的可编辑模板补内部快照版本；用户原文和依赖精确引用保持不变。
func currentTemplateSnapshot(kind Kind, content json.RawMessage, version string) json.RawMessage {
	if kind != KindFlow && kind != KindWorkNode {
		return content
	}
	document, metadata, ok := templateMetadata(content)
	if !ok {
		return content
	}
	if _, exists := metadata["version"]; exists {
		return content
	}
	encoded, err := json.Marshal(version)
	if err != nil {
		return content
	}
	metadata["version"] = encoded
	encoded, err = json.Marshal(metadata)
	if err != nil {
		return content
	}
	document["metadata"] = encoded
	encoded, err = json.Marshal(document)
	if err != nil {
		return content
	}
	return encoded
}

// currentContentEqual 比较当前配置时忽略冻结层为无版本草稿补入的版本，不忽略任何执行依赖。
func currentContentEqual(kind Kind, draft, release json.RawMessage) bool {
	if kind != KindFlow && kind != KindWorkNode {
		return jsonBytesEqual(draft, release)
	}
	_, metadata, ok := templateMetadata(draft)
	if !ok {
		return jsonBytesEqual(draft, release)
	}
	if _, exists := metadata["version"]; exists {
		return jsonBytesEqual(draft, release)
	}
	document, frozen, ok := templateMetadata(release)
	if !ok {
		return false
	}
	delete(frozen, "version")
	encoded, err := json.Marshal(frozen)
	if err != nil {
		return false
	}
	document["metadata"] = encoded
	encoded, err = json.Marshal(document)
	return err == nil && jsonBytesEqual(draft, encoded)
}

func templateMetadata(content json.RawMessage) (map[string]json.RawMessage, map[string]json.RawMessage, bool) {
	var document map[string]json.RawMessage
	if json.Unmarshal(content, &document) != nil || document == nil {
		return nil, nil, false
	}
	var metadata map[string]json.RawMessage
	if json.Unmarshal(document["metadata"], &metadata) != nil || metadata == nil {
		return nil, nil, false
	}
	return document, metadata, true
}
