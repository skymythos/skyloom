package dagrun

type StageFileScope string

const (
	StageFileCode     StageFileScope = "code"
	StageFileArtifact StageFileScope = "artifact"
)

type StageFile struct {
	Path            string `json:"path"`
	Name            string `json:"name"`
	Size            int64  `json:"size"`
	Digest          string `json:"digest"`
	DigestAlgorithm string `json:"digestAlgorithm"`
	MediaType       string `json:"mediaType"`
	Text            bool   `json:"text"`
}

type StageFileList struct {
	WorkNodeID string         `json:"workNodeId"`
	Scope      StageFileScope `json:"scope"`
	Revision   string         `json:"revision,omitempty"`
	Files      []StageFile    `json:"files"`
}

type StageFileChunk struct {
	StageFile
	WorkNodeID string         `json:"workNodeId"`
	Scope      StageFileScope `json:"scope"`
	Revision   string         `json:"revision,omitempty"`
	Offset     int64          `json:"offset"`
	NextOffset int64          `json:"nextOffset"`
	DataBase64 string         `json:"dataBase64"`
	Done       bool           `json:"done"`
}

type StageDiffChunk struct {
	WorkNodeID   string
	BaseRevision string
	Revision     string
	Offset       int64
	DataBase64   string
	NextOffset   int64
	Done         bool
}
