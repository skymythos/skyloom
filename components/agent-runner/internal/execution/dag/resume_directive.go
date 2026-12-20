package dagrun

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

func (directive ResumeDirective) Validate(targetWorkNodeID string) error {
	if strings.TrimSpace(directive.ID) == "" {
		return errors.New("resume directive ID is required")
	}
	if directive.TargetWorkNodeID != targetWorkNodeID {
		return fmt.Errorf("resume directive target %q does not match stage %q", directive.TargetWorkNodeID, targetWorkNodeID)
	}
	if strings.TrimSpace(directive.CreatedBy) == "" {
		return errors.New("resume directive creator is required")
	}
	if directive.CreatedAt.IsZero() {
		return errors.New("resume directive creation time is required")
	}
	if directive.Text == "" && directive.Markdown == "" {
		return errors.New("resume directive text or Markdown is required")
	}
	if err := directive.validateText(); err != nil {
		return err
	}
	return directive.validateMarkdown()
}

func (directive ResumeDirective) validateText() error {
	textSize := int64(len([]byte(directive.Text)))
	if textSize > MaxResumeDirectiveTextBytes {
		return fmt.Errorf("resume directive text exceeds %d bytes", MaxResumeDirectiveTextBytes)
	}
	if directive.Text == "" {
		if directive.TextSHA256 != "" || directive.TextSize != 0 {
			return errors.New("resume directive text metadata requires text content")
		}
		return nil
	}
	if directive.TextSize != textSize {
		return fmt.Errorf("resume directive text size = %d, want %d", directive.TextSize, textSize)
	}
	wantTextSHA256 := fmt.Sprintf("%x", sha256.Sum256([]byte(directive.Text)))
	if directive.TextSHA256 != wantTextSHA256 {
		return errors.New("resume directive text sha256 does not match content")
	}
	return nil
}

func (directive ResumeDirective) validateMarkdown() error {
	markdownSize := int64(len([]byte(directive.Markdown)))
	if markdownSize > MaxResumeDirectiveMarkdownBytes {
		return fmt.Errorf("resume directive Markdown exceeds %d bytes", MaxResumeDirectiveMarkdownBytes)
	}
	if directive.Markdown == "" {
		return directive.validateEmptyMarkdown()
	}
	if !isValidDirectiveFilename(directive.Filename) {
		return errors.New("resume directive Markdown filename must be a base filename")
	}
	if directive.MarkdownSize != markdownSize {
		return fmt.Errorf("resume directive Markdown size = %d, want %d", directive.MarkdownSize, markdownSize)
	}
	wantSHA256 := fmt.Sprintf("%x", sha256.Sum256([]byte(directive.Markdown)))
	if directive.MarkdownSHA256 != wantSHA256 {
		return errors.New("resume directive Markdown sha256 does not match content")
	}
	return nil
}

func (directive ResumeDirective) validateEmptyMarkdown() error {
	if directive.MarkdownSHA256 != "" || directive.MarkdownSize != 0 || directive.Filename != "" {
		return errors.New("resume directive Markdown metadata requires Markdown content")
	}
	return nil
}

func isValidDirectiveFilename(name string) bool {
	if name == "" || strings.ContainsAny(name, `/\\`) {
		return false
	}
	return filepath.Base(name) == name && name != "." && name != ".."
}
