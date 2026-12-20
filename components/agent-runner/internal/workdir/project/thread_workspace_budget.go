package project

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"

	api "github.com/SkyMythos-ai/fusion-harness/contracts/agentconversation/v1"
)

var errThreadArchiveBudget = errors.New("thread archive exceeds safe budget")

type threadArchiveBudget struct{ remaining int64 }

func (b *threadArchiveBudget) take(size int64) error {
	if size > b.remaining {
		return errThreadArchiveBudget
	}
	b.remaining -= size
	return nil
}

type threadArchiveWriter struct {
	output io.Writer
	budget *threadArchiveBudget
}

func (w threadArchiveWriter) Write(content []byte) (int, error) {
	if err := w.budget.take(int64(len(content))); err != nil {
		return 0, err
	}
	return w.output.Write(content)
}

func encodeThreadRepositoryArchive(ctx context.Context, output io.Writer, reader *trustedRepositoryReader, changes sessionRepositoryChangesResponse) error {
	encoder := json.NewEncoder(output)
	if _, err := io.WriteString(output, `{"changes":`); err != nil {
		return err
	}
	if err := encoder.Encode(changes); err != nil {
		return err
	}
	if _, err := io.WriteString(output, `,"diffs":{`); err != nil {
		return err
	}
	for index, file := range changes.Files {
		if err := encodeThreadDiff(ctx, output, encoder, reader, changes.Repository.Head, file, index); err != nil {
			return err
		}
	}
	_, err := io.WriteString(output, `}}`)
	return err
}

func encodeThreadDiff(ctx context.Context, output io.Writer, encoder *json.Encoder, reader *trustedRepositoryReader, head string, file sessionRepositoryFile, index int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	diff, err := readTrustedRepositoryDiff(ctx, reader, head, file)
	if err != nil || diff.Truncated {
		return errors.Join(errRepositoryReadRestricted, err)
	}
	if index != 0 {
		if _, err = io.WriteString(output, ","); err != nil {
			return err
		}
	}
	if err = encoder.Encode(file.Path); err != nil {
		return err
	}
	if _, err = io.WriteString(output, ":"); err != nil {
		return err
	}
	return encoder.Encode(diff)
}

func (w *ThreadWorkspace) archiveRepositoryBudget(ctx context.Context, state *os.Root, thread api.Thread, repo api.ThreadRepository, budget *threadArchiveBudget) error {
	reader, err := newTrustedRepositoryReader(ctx, repo.WorktreePath, w.root)
	if err != nil {
		return err
	}
	defer func() { _ = reader.Close() }()
	files, truncated, err := readTrustedRepositoryChanges(ctx, reader, repo.Head)
	if err != nil || truncated {
		return errors.Join(errRepositoryReadRestricted, err)
	}
	key := threadRepositoryKey(repo)
	changes := sessionRepositoryChangesResponse{Repository: sessionRepository{Path: key, Name: repo.Name, Branch: "skybot/" + thread.Name, Head: repo.Head}, Files: files}
	file, err := state.OpenFile("archive.pending/repositories/"+threadRepositoryArchiveName(key)+".json", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	err = encodeThreadRepositoryArchive(ctx, threadArchiveWriter{output: file, budget: budget}, reader, changes)
	return errors.Join(err, file.Sync(), file.Close())
}

func decodeThreadRepositoryArchive(input io.Reader, limit int64) (threadRepositoryArchive, error) {
	limited := &io.LimitedReader{R: input, N: limit + 1}
	decoder := json.NewDecoder(limited)
	var archive threadRepositoryArchive
	if err := decoder.Decode(&archive); err != nil {
		return archive, err
	}
	err := decoder.Decode(new(any))
	if limited.N == 0 || !errors.Is(err, io.EOF) {
		return archive, errRepositoryReadRestricted
	}
	return archive, nil
}
