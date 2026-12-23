package operation

import (
	"encoding/json"
	"testing"
)

func TestEmbeddedCatalogDoesNotExposeRetiredWorkspaceEmbedding(t *testing.T) {
	catalog, err := NewCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{
		"workspaceEmbeddingCredentialSet",
		"workspaceEmbeddingCredentialStatus",
		"workspaceEmbeddingCredentialDelete",
		"workspaceEmbeddingModelListAvailable",
	} {
		t.Run(id, func(t *testing.T) {
			if _, exists := catalog.Describe(id); exists {
				t.Errorf("embedded catalog still describes retired operation %s", id)
			}
			for _, definition := range catalog.Search(id, 20) {
				if definition.OperationID == id {
					t.Errorf("embedded catalog still discovers retired operation %s", id)
				}
			}
		})
	}
}

func TestEmbeddedKnowledgeCreationContractHasNoWorkspaceEmbeddingSelection(t *testing.T) {
	catalog, err := NewCatalog()
	if err != nil {
		t.Fatal(err)
	}
	raw, exists := catalog.Describe("knowledgeBaseCreate")
	if !exists {
		t.Fatal("knowledge creation contract is missing")
	}
	var contract struct {
		Operation struct {
			RequestSchema struct {
				Ref string `json:"$ref"`
			} `json:"requestSchema"`
		} `json:"operation"`
		Components struct {
			Schemas map[string]struct {
				Properties map[string]json.RawMessage `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &contract); err != nil {
		t.Fatal(err)
	}
	if contract.Operation.RequestSchema.Ref != "#/components/schemas/CreateKnowledgeBaseInput" {
		t.Fatal("knowledge creation no longer references its expected input schema")
	}
	schema, exists := contract.Components.Schemas["CreateKnowledgeBaseInput"]
	if !exists || schema.Properties["ownerWorkspaceId"] == nil || schema.Properties["name"] == nil {
		t.Fatal("knowledge creation contract lost its required business fields")
	}
	if _, exists := schema.Properties["embedding"]; exists {
		t.Fatal("embedded knowledge creation contract still accepts workspace embedding selection")
	}
}
