// Package artifactgenerate materializes frozen artifact configuration inputs.
package artifactgenerate

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	artifacttemplate "github.com/SkyMythos-ai/fusion-harness/libraries/execution/artifacttemplate"
)

const maxInputBytes = 8 << 20

var ErrInput = errors.New("invalid artifact generation input")

// Input is a data-only generation snapshot. The caller must resolve and freeze
// authorized environment values before invoking the generator.
type Input struct {
	Environment string            `json:"environment"`
	Platform    map[string]string `json:"platform"`
	Artifacts   []Artifact        `json:"artifacts"`
}
type Artifact struct {
	Kind    string            `json:"kind"`
	ID      string            `json:"id"`
	Version string            `json:"version"`
	Values  map[string]string `json:"values"`
	Info    json.RawMessage   `json:"info"`
	Files   []File            `json:"files"`
}
type File struct {
	Path     string `json:"path"`
	Format   string `json:"format"`
	Template string `json:"template"`
}

// GenerateEncoded 从 reader 读取有大小上限的单个 JSON 快照并生成文件。
// 调用方持有 reader；输入无效或存在多余 JSON 时不会创建输出目录。
func GenerateEncoded(reader io.Reader, output string) error {
	encoded, err := io.ReadAll(io.LimitReader(reader, maxInputBytes+1))
	if err != nil || len(encoded) > maxInputBytes {
		return ErrInput
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	var request Input
	if decoder.Decode(&request) != nil {
		return ErrInput
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return ErrInput
	}
	return Generate(request, output)
}

// Generate validates and renders all files before creating a fresh output
// directory. Existing output is never overwritten; errors remove partial output.
func Generate(input Input, output string) error {
	if strings.TrimSpace(input.Environment) == "" || len(input.Artifacts) == 0 || len(input.Artifacts) > 256 || output == "" {
		return ErrInput
	}
	files := map[string][]byte{}
	total := 0
	for _, artifact := range input.Artifacts {
		if artifact.Kind != "skill" && artifact.Kind != "mcp" && artifact.Kind != "agent" {
			return ErrInput
		}
		if artifact.ID == "" || artifact.Version == "" || len(artifact.Files) == 0 {
			return ErrInput
		}
		var info map[string]any
		if len(artifact.Info) != 0 && json.Unmarshal(artifact.Info, &info) != nil {
			return ErrInput
		}
		context, err := json.Marshal(map[string]any{"environment": input.Environment, "platform": input.Platform, "artifact": artifact.Values, "info": artifact.Info, "identity": map[string]string{"kind": artifact.Kind, "id": artifact.ID, "version": artifact.Version}})
		if err != nil {
			return ErrInput
		}
		for _, file := range artifact.Files {
			if file.Path == "." || !filepath.IsLocal(file.Path) || strings.Contains(file.Path, "\\") || path.Clean(file.Path) != file.Path || len(files) >= 1024 {
				return ErrInput
			}
			if _, exists := files[file.Path]; exists {
				return ErrInput
			}
			if len(file.Template) > maxInputBytes {
				return ErrInput
			}
			var refs []string
			if file.Format == "json" {
				refs, err = artifacttemplate.ReferencesJSON(json.RawMessage(file.Template))
			} else {
				refs, err = artifacttemplate.ReferencesText(file.Template)
			}
			if err != nil {
				return ErrInput
			}
			for _, ref := range refs {
				namespace, key, qualified := strings.Cut(ref, ".")
				if qualified && (namespace == "platform" || namespace == "artifact") {
					values := input.Platform
					if namespace == "artifact" {
						values = artifact.Values
					}
					if _, ok := values[key]; !ok {
						return errors.New("required environment variable is missing")
					}
				}
			}
			var rendered []byte
			switch file.Format {
			case "json":
				rendered, err = artifacttemplate.JSON(json.RawMessage(file.Template), context)
			case "text":
				var text string
				text, err = artifacttemplate.Text(file.Template, context, true, nil)
				rendered = []byte(text)
			default:
				return ErrInput
			}
			if err != nil {
				return errors.New("artifact template generation failed")
			}
			total += len(rendered)
			if total > maxInputBytes {
				return ErrInput
			}
			files[file.Path] = rendered
		}
	}
	if err := os.Mkdir(output, 0o700); err != nil {
		return errors.New("generation output must be a new directory")
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(output)
		}
	}()
	root, err := os.OpenRoot(output)
	if err != nil {
		return err
	}
	defer root.Close()
	for name, content := range files {
		if err := root.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			return err
		}
		file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return err
		}
		_, writeErr := file.Write(content)
		closeErr := file.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	complete = true
	return nil
}
