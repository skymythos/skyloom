package githubwiki

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var objectIDPattern = regexp.MustCompile(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`)

const treeOutputLimit = 8 << 20
const treeEntryLimit = 10000

type treeFile struct {
	path, objectID string
	size           int64
}

func (r *Reader) readDocuments(ctx context.Context, session gitSession, web string) ([]Document, error) {
	output, err := session.run(ctx, treeOutputLimit, readTree, "")
	if err != nil {
		return nil, err
	}
	files, err := r.documentFiles(output)
	if err != nil {
		return nil, err
	}
	documents := make([]Document, 0, len(files))
	for _, file := range files {
		content, err := session.run(ctx, r.options.MaxFileBytes, readBlob, file.objectID)
		if err != nil {
			return nil, err
		}
		if int64(len(content)) != file.size || !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0 {
			return nil, fmt.Errorf("%w: %s is not UTF-8 text", ErrContent, file.path)
		}
		if err := checkRepositorySize(session.directory, r.options.MaxRepositoryBytes); err != nil {
			return nil, err
		}
		title, mediaType := documentFormat(file.path)
		documents = append(documents, Document{Path: file.path, Title: title, CanonicalURL: documentURL(web, file.path), Revision: file.objectID, MediaType: mediaType, Content: content})
	}
	return documents, nil
}

func documentURL(web, filename string) string {
	parts := strings.Split(strings.TrimSuffix(filename, path.Ext(filename)), "/")
	for index, part := range parts {
		parts[index] = url.PathEscape(part)
	}
	return web + "/" + strings.Join(parts, "/")
}

func (r *Reader) documentFiles(output []byte) ([]treeFile, error) {
	entries := bytes.Split(bytes.TrimSuffix(output, []byte{0}), []byte{0})
	if len(entries) > treeEntryLimit {
		return nil, fmt.Errorf("%w: Git tree entries", ErrLimit)
	}
	files, total := []treeFile{}, int64(0)
	for _, entry := range entries {
		if len(entry) == 0 {
			continue
		}
		file, err := parseTreeFile(entry)
		if err != nil {
			return nil, err
		}
		if _, mediaType := documentFormat(file.path); mediaType == "" {
			continue
		}
		total += file.size
		if file.size > r.options.MaxFileBytes || total > r.options.MaxTotalBytes || len(files) >= r.options.MaxDocuments {
			return nil, fmt.Errorf("%w: Wiki document pages", ErrLimit)
		}
		files = append(files, file)
	}
	if len(files) == 0 {
		return nil, ErrNoDocuments
	}
	return files, nil
}

func parseTreeFile(entry []byte) (treeFile, error) {
	metadata, name, ok := bytes.Cut(entry, []byte{'\t'})
	fields := strings.Fields(string(metadata))
	if !ok || len(fields) != 4 || !regularBlob(fields) || !validDocumentPath(string(name)) {
		return treeFile{}, fmt.Errorf("%w: unsupported Git tree entry", ErrContent)
	}
	size, err := strconv.ParseInt(fields[3], 10, 64)
	if err != nil || size < 0 {
		return treeFile{}, fmt.Errorf("%w: invalid blob size", ErrContent)
	}
	return treeFile{path: string(name), objectID: fields[2], size: size}, nil
}

func regularBlob(fields []string) bool {
	return (fields[0] == "100644" || fields[0] == "100755") && fields[1] == "blob" && objectIDPattern.MatchString(fields[2])
}

func validDocumentPath(value string) bool {
	if value == "" || len(value) > 2048 || !utf8.ValidString(value) || path.Clean(value) != value || value == "." || value == ".." || strings.HasPrefix(value, "../") || strings.HasPrefix(value, "/") || strings.Contains(value, "\\") {
		return false
	}
	return !strings.ContainsFunc(value, unicode.IsControl)
}

func documentFormat(filename string) (string, string) {
	base := path.Base(filename)
	extension := path.Ext(base)
	title := strings.TrimSuffix(base, extension)
	if strings.EqualFold(title, "_Sidebar") || strings.EqualFold(title, "_Footer") {
		return "", ""
	}
	switch strings.ToLower(extension) {
	case ".markdown", ".mdown", ".mkdn", ".md":
		return title, "text/markdown"
	case ".textile", ".rdoc", ".org", ".creole", ".mediawiki", ".wiki", ".rst", ".asciidoc", ".adoc", ".asc", ".pod", ".txt":
		return title, "text/plain"
	default:
		return "", ""
	}
}
