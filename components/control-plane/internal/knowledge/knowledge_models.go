package knowledge

// KnowledgeModelType describes the AI Gateway role used by the managed
// LightRAG runtime. Audio/ASR is deliberately absent from the Knowledge plane.
type DataPlaneModelType string

const (
	DataPlaneModelChat      DataPlaneModelType = "chat"
	DataPlaneModelEmbedding DataPlaneModelType = "embedding"
	DataPlaneModelRerank    DataPlaneModelType = "rerank"
	DataPlaneModelVLLM      DataPlaneModelType = "vllm"
)

type DataPlaneModelParameters struct {
	EmbeddingDimension int  `json:"embeddingDimension,omitempty"`
	SupportsVision     bool `json:"supportsVision,omitempty"`
	MaxConcurrency     int  `json:"maxConcurrency,omitempty"`
}
