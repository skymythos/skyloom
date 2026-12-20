package workflow

type draftImportResponse[T any] struct {
	Definition          T        `json:"definition"`
	SuggestedVersion    string   `json:"suggestedVersion"`
	MissingDependencies []string `json:"missingDependencies"`
}

type missingDependenciesData struct {
	MissingDependencies []string `json:"missingDependencies"`
}
