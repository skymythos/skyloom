package groupmaterials

import (
	"context"
	"encoding/json"
	"errors"

	gc "github.com/SkyMythos-ai/fusion-harness/contracts/groupcontext"
)

type checkpoint struct{ RawKey, RawDigest, ResultKey, ResultDigest string }

func (s *Service) process(ctx context.Context, input, token string, m gc.Material, fetch Fetch) (gc.Material, error) {
	var sourceErr error
	if s.SourceCheck != nil {
		m.SourceURL, sourceErr = s.SourceCheck(ctx, m.Attachment)
	}
	if sourceErr != nil && !errors.Is(sourceErr, ErrSourceUnavailable) {
		return m, sourceErr
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO fusion_group_material_files(input_id,attachment_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, input, m.ID)
	if err != nil {
		return m, err
	}
	var c checkpoint
	err = s.Pool.QueryRow(ctx, `SELECT raw_key,raw_digest,result_key,result_digest FROM fusion_group_material_files WHERE input_id=$1 AND attachment_id=$2`, input, m.ID).Scan(&c.RawKey, &c.RawDigest, &c.ResultKey, &c.ResultDigest)
	if err != nil {
		return m, err
	}
	if errors.Is(sourceErr, ErrSourceUnavailable) {
		return s.saveResult(ctx, input, token, failed(m, "source_unavailable"))
	}
	if c.ResultKey != "" {
		return s.readResult(ctx, c)
	}
	m, err = s.extractMaterial(ctx, input, token, m, fetch, c)
	if err != nil {
		return m, err
	}
	return s.saveResult(ctx, input, token, m)
}

func (s *Service) extractMaterial(ctx context.Context, input, token string, m gc.Material, fetch Fetch, c checkpoint) (gc.Material, error) {
	body, err := s.raw(ctx, input, token, m, fetch, c)
	if errors.Is(err, ErrLimit) {
		return failed(m, "size_limit"), nil
	}
	if errors.Is(err, ErrSourceUnavailable) {
		return failed(m, "source_unavailable"), nil
	}
	if err != nil {
		return m, err
	}
	return s.Parser.ParseResult(ctx, m, body)
}

func (s *Service) saveResult(ctx context.Context, input, token string, m gc.Material) (gc.Material, error) {
	raw, _ := json.Marshal(m)
	digest := gc.Digest(raw)
	key := "org/group-materials/" + input + "/results/" + digest
	if err := s.put(ctx, key, raw); err != nil {
		return m, err
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE fusion_group_material_files SET state=$3,result_key=$4,result_digest=$5,source=$7 WHERE input_id=$1 AND attachment_id=$2 AND EXISTS(SELECT 1 FROM fusion_group_material_inputs WHERE id=$1 AND lease_token=$6 AND lease_until>now())`, input, m.ID, m.State, key, digest, token, publicSource(m))
	if err == nil && tag.RowsAffected() != 1 {
		err = ErrWaiting
	}
	return m, err
}

func (s *Service) raw(ctx context.Context, input, token string, m gc.Material, fetch Fetch, c checkpoint) ([]byte, error) {
	if c.RawKey != "" {
		body, err := s.Bodies.Get(ctx, c.RawKey, MaxFileBytes)
		if err != nil {
			return nil, err
		}
		if gc.Digest(body) != c.RawDigest {
			return nil, ErrInvalid
		}
		return body, nil
	}
	return s.downloadRaw(ctx, input, token, m, fetch)
}

func (s *Service) downloadRaw(ctx context.Context, input, token string, m gc.Material, fetch Fetch) ([]byte, error) {
	_, err := s.Pool.Exec(ctx, `UPDATE fusion_group_material_files SET state='downloading' WHERE input_id=$1 AND attachment_id=$2`, input, m.ID)
	if err != nil {
		return nil, err
	}
	body, err := fetch(ctx, m.Attachment)
	if err != nil {
		return nil, err
	}
	if len(body) > MaxFileBytes {
		return nil, ErrLimit
	}
	var used int64
	if err = s.Pool.QueryRow(ctx, `SELECT coalesce(sum(raw_bytes),0) FROM fusion_group_material_files WHERE input_id=$1`, input).Scan(&used); err != nil {
		return nil, err
	}
	if used+int64(len(body)) > 32<<20 {
		return nil, ErrLimit
	}
	digest := gc.Digest(body)
	key := "org/group-materials/" + input + "/raw/" + digest
	if err = s.put(ctx, key, body); err != nil {
		return nil, err
	}
	tag, err := s.Pool.Exec(ctx, `UPDATE fusion_group_material_files SET state='parsing',raw_key=$3,raw_digest=$4,raw_bytes=$6 WHERE input_id=$1 AND attachment_id=$2 AND raw_key='' AND EXISTS(SELECT 1 FROM fusion_group_material_inputs WHERE id=$1 AND lease_token=$5 AND lease_until>now())`, input, m.ID, key, digest, token, len(body))
	if err == nil && tag.RowsAffected() != 1 {
		err = ErrWaiting
	}
	return body, err
}

func (s *Service) readResult(ctx context.Context, c checkpoint) (gc.Material, error) {
	var m gc.Material
	raw, err := s.Bodies.Get(ctx, c.ResultKey, 1<<20)
	if err != nil {
		return m, err
	}
	if gc.Digest(raw) != c.ResultDigest || json.Unmarshal(raw, &m) != nil {
		return m, ErrInvalid
	}
	return m, nil
}
