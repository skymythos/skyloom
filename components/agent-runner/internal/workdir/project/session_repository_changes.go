package project

import (
	"bytes"
	"context"
	"errors"
	"sort"
	"strings"
)

func readRepositoryChanges(ctx context.Context, directory, head string) ([]sessionRepositoryFile, bool, error) {
	reader, err := newTrustedRepositoryReader(ctx, directory, directory)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = reader.Close() }()
	return readTrustedRepositoryChanges(ctx, reader, resolvedRepositoryHead(ctx, reader, head))
}

func readTrustedRepositoryChanges(ctx context.Context, reader *trustedRepositoryReader, head string) ([]sessionRepositoryFile, bool, error) {
	directory := reader.Directory()
	baseline, err := repositoryChangesBaseline(ctx, directory, head, reader)
	if err != nil {
		return nil, false, err
	}
	output, err := reader.Run(ctx, "diff", "--raw", "-z", "--no-ext-diff", "--no-textconv", "-M", baseline, "--")
	if err != nil {
		return nil, false, err
	}
	files, truncated, err := parseRepositoryRawChanges(output)
	if err != nil || truncated {
		return files, truncated, err
	}
	files, err = readRepositoryConflicts(ctx, directory, files, reader)
	if err != nil {
		return nil, false, err
	}
	untracked, err := reader.Run(ctx, "ls-files", "-z", "--others", "--exclude-standard", "--")
	if err != nil {
		return nil, false, err
	}
	files, truncated, err = appendRepositoryUntracked(ctx, directory, head, files, untracked, reader)
	if err != nil || truncated {
		return files, truncated, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, false, nil
}

func repositoryChangesBaseline(ctx context.Context, directory, head string, reader *trustedRepositoryReader) (string, error) {
	if head != "" {
		return head, nil
	}
	output, err := reader.Run(ctx, "hash-object", "-t", "tree", "/dev/null")
	return strings.TrimSpace(string(output)), err
}

func parseRepositoryRawChanges(output []byte) ([]sessionRepositoryFile, bool, error) {
	records := bytes.Split(output, []byte{0})
	files := make([]sessionRepositoryFile, 0)
	for index := 0; index < len(records); {
		if len(records[index]) == 0 {
			index++
			continue
		}
		file, next, err := parseRepositoryRawChange(records, index)
		if err != nil {
			return nil, false, err
		}
		files = append(files, file)
		if len(files) >= maxRepositoryChanges {
			return files, true, nil
		}
		index = next
	}
	return files, false, nil
}

func parseRepositoryRawChange(records [][]byte, index int) (sessionRepositoryFile, int, error) {
	record := records[index]
	if record[0] != ':' || index+1 >= len(records) {
		return sessionRepositoryFile{}, 0, errors.New("invalid git diff")
	}
	fields := bytes.Fields(record)
	if len(fields) != 5 {
		return sessionRepositoryFile{}, 0, errors.New("invalid git diff metadata")
	}
	code := string(fields[4])
	name, oldName, next := string(records[index+1]), "", index+2
	if strings.HasPrefix(code, "R") || strings.HasPrefix(code, "C") {
		if next >= len(records) {
			return sessionRepositoryFile{}, 0, errors.New("invalid git rename")
		}
		oldName, name, next = name, string(records[next]), next+1
	}
	if !validSessionFilePath(name) || oldName != "" && !validSessionFilePath(oldName) {
		return sessionRepositoryFile{}, 0, errors.New("invalid git path")
	}
	return sessionRepositoryFile{Path: name, OldPath: oldName, Status: rawRepositoryStatus(code)}, next, nil
}

func readRepositoryConflicts(ctx context.Context, directory string, files []sessionRepositoryFile, reader *trustedRepositoryReader) ([]sessionRepositoryFile, error) {
	output, err := reader.Run(ctx, "ls-files", "-z", "--unmerged", "--")
	if err != nil {
		return nil, err
	}
	conflicts, err := parseRepositoryConflicts(output)
	if err != nil {
		return nil, err
	}
	for name := range conflicts {
		files = markRepositoryConflict(files, name)
	}
	return files, nil
}

func parseRepositoryConflicts(output []byte) (map[string]struct{}, error) {
	conflicts := map[string]struct{}{}
	for record := range strings.SplitSeq(string(output), "\x00") {
		if len(record) == 0 {
			continue
		}
		_, name, found := strings.Cut(record, "\t")
		if !found {
			return nil, errors.New("invalid unmerged entry")
		}
		if !validSessionFilePath(name) {
			return nil, errors.New("invalid git path")
		}
		conflicts[name] = struct{}{}
	}
	return conflicts, nil
}

func markRepositoryConflict(files []sessionRepositoryFile, name string) []sessionRepositoryFile {
	for index := range files {
		if files[index].Path == name {
			files[index].Status, files[index].OldPath = "conflicted", ""
			return files
		}
	}
	return append(files, sessionRepositoryFile{Path: name, Status: "conflicted"})
}

func appendRepositoryUntracked(ctx context.Context, directory, head string, files []sessionRepositoryFile, output []byte, reader *trustedRepositoryReader) ([]sessionRepositoryFile, bool, error) {
	for value := range strings.SplitSeq(string(output), "\x00") {
		if len(value) == 0 {
			continue
		}
		name := value
		if !validSessionFilePath(name) {
			return nil, false, errors.New("invalid git path")
		}
		updated, collapsed, err := collapseRepositoryDeletion(ctx, directory, head, files, name, reader)
		if err != nil {
			return nil, false, err
		}
		files = updated
		if !collapsed {
			files = append(files, sessionRepositoryFile{Path: name, Status: "untracked"})
		}
		if len(files) >= maxRepositoryChanges {
			return files, true, nil
		}
	}
	return files, false, nil
}

func collapseRepositoryDeletion(ctx context.Context, directory, head string, files []sessionRepositoryFile, name string, reader *trustedRepositoryReader) ([]sessionRepositoryFile, bool, error) {
	for index := range files {
		if files[index].Path != name || files[index].Status != "deleted" {
			continue
		}
		equal, err := workingFileMatchesHead(ctx, directory, head, name, reader)
		if err != nil {
			return nil, false, err
		}
		if equal {
			return append(files[:index], files[index+1:]...), true, nil
		}
		files[index].Status = "modified"
		return files, true, nil
	}
	return files, false, nil
}

func resolvedRepositoryHead(ctx context.Context, reader *trustedRepositoryReader, head string) string {
	if head != "HEAD" {
		return head
	}
	value, err := reader.Run(ctx, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(value))
}
