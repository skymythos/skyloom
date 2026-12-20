package groupcontext

// MaterialMessage 独立于正文压缩窗口，保留截止水位内的附件与精确来源修订。
// 例如第 1 条上传、随后讨论 70 条，正文可压缩，但附件仍参与固定输入。
type MaterialMessage struct {
	MessageReference
	Author      string       `json:"author"`
	Attachments []Attachment `json:"attachments"`
}

// Attachment 来自可信 IM 事件，仅定位原消息资源，不授予下载或执行权限。
type Attachment struct {
	ID          string `json:"id"`
	MessageID   string `json:"messageId"`
	ResourceKey string `json:"resourceKey"`
	Name        string `json:"name"`
	Kind        string `json:"kind"`
}

// Material 固定一轮任务使用的材料、解析状态及来源；正文只在受权 Runner 输入中使用。
type Material struct {
	SourceURL   string `json:"sourceUrl,omitempty"`
	RuntimePath string `json:"runtimePath,omitempty"`
	MediaType   string `json:"mediaType,omitempty"`
	Attachment
	Author        string            `json:"author"`
	MessageSeq    int64             `json:"messageSeq"`
	State         string            `json:"state"`
	FailureCode   string            `json:"failureCode,omitempty"`
	Digest        string            `json:"digest,omitempty"`
	ParserVersion string            `json:"parserVersion"`
	Sections      []MaterialSection `json:"sections,omitempty"`
}

type MaterialSection struct {
	Location string `json:"location"`
	Text     string `json:"text"`
}

// MaterialInput 是独立不可变材料快照，绑定原讨论快照和本人执行，不改写群快照。
type MaterialInput struct {
	ID                   string     `json:"id"`
	DiscussionSnapshotID string     `json:"discussionSnapshotId"`
	Digest               string     `json:"digest"`
	Materials            []Material `json:"materials"`
}

// MaterialSummary 不含正文、凭据或私人路径，可投影到同一 Work 和报告版本。
type MaterialSummary struct {
	Revision        int64            `json:"revision,omitempty"`
	State           string           `json:"state,omitempty"`
	AcceptedPartial bool             `json:"acceptedPartial,omitempty"`
	InputID         string           `json:"inputId"`
	Digest          string           `json:"digest"`
	Total           int              `json:"total"`
	Ready           int              `json:"ready"`
	Partial         int              `json:"partial"`
	Failed          int              `json:"failed"`
	Sources         []MaterialSource `json:"sources"`
}

type MaterialSource struct {
	SourceURL    string   `json:"sourceUrl,omitempty"`
	SectionCount int      `json:"sectionCount"`
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	MessageID    string   `json:"messageId"`
	State        string   `json:"state"`
	Digest       string   `json:"digest,omitempty"`
	FailureCode  string   `json:"failureCode,omitempty"`
	Locations    []string `json:"locations,omitempty"`
}

func (v MaterialInput) Summary() MaterialSummary {
	s := MaterialSummary{InputID: v.ID, Digest: v.Digest, Total: len(v.Materials), Sources: []MaterialSource{}}
	for _, m := range v.Materials {
		switch m.State {
		case "ready":
			s.Ready++
		case "partial":
			s.Partial++
		case "failed":
			s.Failed++
		}
		x := MaterialSource{ID: m.ID, Name: m.Name, MessageID: m.MessageID, State: m.State, Digest: m.Digest, FailureCode: m.FailureCode, SourceURL: m.SourceURL}
		x.SectionCount = len(m.Sections)
		for _, part := range m.Sections[:min(len(m.Sections), 64)] {
			x.Locations = append(x.Locations, part.Location)
		}
		s.Sources = append(s.Sources, x)
	}
	return s
}

// MaterialCitation 由模型选择、服务器对固定输入逐项核验；正文用 [[ID]] 引用。
type MaterialCitation struct {
	ID         string `json:"id"`
	MaterialID string `json:"materialId"`
	Location   string `json:"location"`
}
