package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/coder/acp-go-sdk/cmd/generate/internal/emit"
	"github.com/coder/acp-go-sdk/cmd/generate/internal/load"
	"github.com/spf13/cobra"
)

func main() {
	if err := newCommand().Execute(); err != nil {
		os.Exit(1)
	}
}

func newCommand() *cobra.Command {
	var schemaDir, outDir string
	command := &cobra.Command{
		Use: "acp-generate", SilenceUsage: true,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			repoRoot, err := findRepoRoot()
			if err != nil {
				return err
			}
			if schemaDir == "" {
				schemaDir = filepath.Join(repoRoot, "schema")
			}
			if outDir == "" {
				outDir = repoRoot
			}
			return generate(schemaDir, outDir)
		},
	}
	command.Flags().StringVar(&schemaDir, "schema", "", "固定 schema 快照目录")
	command.Flags().StringVar(&outDir, "out", "", "生成 Go 文件的目录")
	return command
}

// generate 只读取固定快照；失败返回错误，不下载或更新协议。
func generate(schemaDir, outDir string) error {
	schema, meta, err := readInputs(schemaDir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	if err := emit.WriteConstantsJen(outDir, meta); err != nil {
		return err
	}
	writers := []func(string, *load.Schema, *load.Meta) error{
		emit.WriteTypesJen, emit.WriteDispatchJen, emit.WriteHelpersJen,
	}
	for _, write := range writers {
		if err := write(outDir, schema, meta); err != nil {
			return err
		}
	}
	return nil
}

func readInputs(schemaDir string) (*load.Schema, *load.Meta, error) {
	meta, err := load.ReadMeta(schemaDir)
	if err != nil {
		return nil, nil, err
	}
	schema, err := load.ReadSchema(schemaDir)
	if err != nil {
		return nil, nil, err
	}
	unstableMeta, hasMeta, err := load.ReadMetaUnstable(schemaDir)
	if err != nil {
		return nil, nil, err
	}
	unstableSchema, hasSchema, err := load.ReadSchemaUnstable(schemaDir)
	if err != nil {
		return nil, nil, err
	}
	if hasMeta != hasSchema {
		return nil, nil, fmt.Errorf("unstable schema/meta mismatch")
	}
	if !hasMeta {
		return schema, meta, nil
	}
	if err := load.ApplyMCPOverlay(schemaDir, unstableMeta, unstableSchema); err != nil {
		return nil, nil, err
	}
	mergedMeta, mergedSchema, err := load.MergeStableAndUnstable(meta, schema, unstableMeta, unstableSchema)
	return mergedSchema, mergedMeta, err
}

func findRepoRoot() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	dir := cwd
	for {
		if hasSchema(dir) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("could not locate repository root from %q; ensure schema files exist", cwd)
		}
		dir = parent
	}
}

func hasSchema(dir string) bool {
	if dir == "" {
		return false
	}
	metaPath := filepath.Join(dir, "schema", "meta.json")
	schemaPath := filepath.Join(dir, "schema", "schema.json")
	return fileExists(metaPath) && fileExists(schemaPath)
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	if _, err := os.Stat(path); err == nil {
		return true
	}
	return false
}
