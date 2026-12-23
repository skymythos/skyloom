package project

import (
	"context"
	"errors"
	"os"
	"strings"
)

func readRepositoryDiff(ctx context.Context, root *os.Root, head string, file sessionRepositoryFile) (sessionRepositoryDiffResponse, error) {
	reader, err := newTrustedRepositoryReader(ctx, root.Name(), root.Name())
	if err != nil {
		return sessionRepositoryDiffResponse{}, err
	}
	defer func() { _ = reader.Close() }()
	return readTrustedRepositoryDiff(ctx, reader, resolvedRepositoryHead(ctx, reader, head), file)
}

func readTrustedRepositoryDiff(ctx context.Context, reader *trustedRepositoryReader, head string, file sessionRepositoryFile) (sessionRepositoryDiffResponse, error) {
	root, err := os.OpenRoot(reader.Directory())
	if err != nil {
		return sessionRepositoryDiffResponse{}, err
	}
	defer func() { _ = root.Close() }()
	result := sessionRepositoryDiffResponse{Path: file.Path, OldPath: file.OldPath, Status: file.Status}
	if err := readRepositoryOriginal(ctx, reader, head, file, &result); err != nil {
		return result, err
	}
	if file.Status != "deleted" {
		if err := readRepositoryModified(root, file.Path, &result); err != nil {
			return result, err
		}
	}
	return result, nil
}

func readRepositoryOriginal(ctx context.Context, reader *trustedRepositoryReader, head string, file sessionRepositoryFile, result *sessionRepositoryDiffResponse) error {
	hasOriginal, err := repositoryOriginalAvailable(ctx, reader, head, file)
	if err != nil || !hasOriginal {
		return err
	}
	originalPath := file.Path
	if file.OldPath != "" {
		originalPath = file.OldPath
	}
	objectType, err := reader.Run(ctx, "cat-file", "-t", head+":"+originalPath)
	if err != nil {
		return err
	}
	if strings.TrimSpace(string(objectType)) != "blob" {
		result.Binary = true
		return nil
	}
	content, truncated, err := readRepositoryBlob(ctx, reader, head, originalPath)
	if err != nil {
		return err
	}
	result.Original, result.Binary, _ = repositoryText(content)
	result.Truncated = truncated
	return nil
}

func repositoryOriginalAvailable(ctx context.Context, reader *trustedRepositoryReader, head string, file sessionRepositoryFile) (bool, error) {
	if file.Status == "added" || file.Status == "untracked" {
		return false, nil
	}
	if head == "" {
		return false, errors.New("missing head")
	}
	if file.Status == "conflicted" {
		return conflictHasBase(ctx, reader, file.Path)
	}
	return true, nil
}

func readRepositoryModified(root *os.Root, name string, result *sessionRepositoryDiffResponse) error {
	content, info, err := readRepositoryFile(root, name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		result.Binary = true
		return nil
	}
	text, binary, truncated := repositoryText(content)
	result.Modified = text
	result.Binary = result.Binary || binary
	result.Truncated = result.Truncated || truncated
	return nil
}
