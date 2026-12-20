package agentsession

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/diagnostic/codemode"
)

var errDiagnosticArtifact = errors.New("diagnostic artifact unavailable or scope mismatch")

type diagnosticArtifactIdentity struct {
	DelegationID       string                    `json:"delegationId"`
	ContextID          string                    `json:"contextId"`
	UserID             string                    `json:"userId"`
	SessionID          string                    `json:"sessionId"`
	MethodID           string                    `json:"methodId,omitempty"`
	MethodRevision     string                    `json:"methodRevision,omitempty"`
	MethodSourceDigest string                    `json:"methodSourceDigest,omitempty"`
	InputSchema        json.RawMessage           `json:"inputSchema"`
	RequiredTools      []string                  `json:"requiredTools"`
	Target             sandboxdiagnostic.Target  `json:"target"`
	Origin             *sandboxdiagnostic.Origin `json:"origin"`
}

type diagnosticArtifactProvider struct{ manager *Manager }

var _ sandboxdiagnostic.ArtifactProvider = (*diagnosticArtifactProvider)(nil)

// DiagnosticArtifacts 提供临时诊断会话之外的持久产物访问；传输层须先验证控制面身份并逐调用授权。
func (m *Manager) DiagnosticArtifacts() sandboxdiagnostic.ArtifactProvider {
	return &diagnosticArtifactProvider{manager: m}
}

func (p *diagnosticArtifactProvider) open(ctx context.Context, request sandboxdiagnostic.Request) (*codemode.Journal, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if request.UserID == "" || request.DelegationID == "" || request.ContextID == "" || request.Origin == nil ||
		request.Target.Generation != p.manager.cfg.Generation || !p.manager.diagnosticOwnerMatches(request.Target) {
		return nil, errDiagnosticArtifact
	}
	journal, err := codemode.NewJournal(filepath.Join(p.manager.cfg.Root, "diagnostic-executions"))
	if err != nil {
		return nil, errDiagnosticArtifact
	}
	return journal, nil
}

func (p *diagnosticArtifactProvider) List(ctx context.Context, request sandboxdiagnostic.Request, cursor string) (sandboxdiagnostic.ArtifactPage, error) {
	journal, err := p.open(ctx, request)
	if err != nil {
		return sandboxdiagnostic.ArtifactPage{}, err
	}
	defer func() { _ = journal.Close() }()
	if len(cursor) > 128 {
		return sandboxdiagnostic.ArtifactPage{}, errDiagnosticArtifact
	}
	records, err := journal.ListRecords()
	if err != nil {
		return sandboxdiagnostic.ArtifactPage{}, errDiagnosticArtifact
	}
	refs := make([]sandboxdiagnostic.ArtifactRef, 0)
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return sandboxdiagnostic.ArtifactPage{}, err
		}
		if !diagnosticArtifactMatches(record, request) {
			continue
		}
		phases, err := diagnosticArtifactPhases(journal, request, record.ID)
		if err != nil {
			return sandboxdiagnostic.ArtifactPage{}, err
		}
		refs = append(refs, phases...)
	}
	return diagnosticArtifactPage(refs, cursor), nil
}

func diagnosticArtifactPhases(journal *codemode.Journal, request sandboxdiagnostic.Request, id string) ([]sandboxdiagnostic.ArtifactRef, error) {
	refs := make([]sandboxdiagnostic.ArtifactRef, 0, 2)
	for _, phase := range []string{"accepted", "terminal"} {
		raw, digest, err := journal.Artifact(id, phase)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		var record codemode.Record
		if err != nil || json.Unmarshal(raw, &record) != nil || !diagnosticArtifactMatches(record, request) {
			return nil, errDiagnosticArtifact
		}
		acknowledged, err := journal.IsAcknowledged(id, phase)
		if err != nil {
			return nil, errDiagnosticArtifact
		}
		if acknowledged {
			continue
		}
		refs = append(refs, sandboxdiagnostic.ArtifactRef{ExecutionID: id, Phase: phase, Digest: digest, Size: len(raw)})
	}
	return refs, nil
}

func diagnosticArtifactKey(ref sandboxdiagnostic.ArtifactRef) string {
	return ref.ExecutionID + ":" + ref.Phase
}

func diagnosticArtifactPage(refs []sandboxdiagnostic.ArtifactRef, cursor string) sandboxdiagnostic.ArtifactPage {
	sort.Slice(refs, func(i, j int) bool { return diagnosticArtifactKey(refs[i]) < diagnosticArtifactKey(refs[j]) })
	page := sandboxdiagnostic.ArtifactPage{Artifacts: []sandboxdiagnostic.ArtifactRef{}}
	for _, ref := range refs {
		if strings.Compare(diagnosticArtifactKey(ref), cursor) <= 0 {
			continue
		}
		if len(page.Artifacts) == sandboxdiagnostic.MaxArtifactPageSize {
			page.NextCursor = diagnosticArtifactKey(page.Artifacts[len(page.Artifacts)-1])
			break
		}
		page.Artifacts = append(page.Artifacts, ref)
	}
	return page
}

func (p *diagnosticArtifactProvider) Read(ctx context.Context, request sandboxdiagnostic.Request, ref sandboxdiagnostic.ArtifactRef, offset, limit int) (sandboxdiagnostic.ArtifactChunk, error) {
	journal, err := p.open(ctx, request)
	if err != nil {
		return sandboxdiagnostic.ArtifactChunk{}, err
	}
	defer func() { _ = journal.Close() }()
	raw, err := diagnosticArtifactBody(journal, request, ref)
	if err != nil {
		return sandboxdiagnostic.ArtifactChunk{}, err
	}
	if offset < 0 || offset >= len(raw) || limit < 1 || limit > sandboxdiagnostic.MaxArtifactChunkBytes {
		return sandboxdiagnostic.ArtifactChunk{}, errDiagnosticArtifact
	}
	if err := ctx.Err(); err != nil {
		return sandboxdiagnostic.ArtifactChunk{}, err
	}
	end := offset + min(limit, len(raw)-offset)
	return sandboxdiagnostic.ArtifactChunk{ArtifactRef: ref, Offset: offset, Data: raw[offset:end], EOF: end == len(raw)}, nil
}

func diagnosticArtifactBody(journal *codemode.Journal, request sandboxdiagnostic.Request, ref sandboxdiagnostic.ArtifactRef) ([]byte, error) {
	raw, digest, err := journal.Artifact(ref.ExecutionID, ref.Phase)
	var record codemode.Record
	if err != nil || json.Unmarshal(raw, &record) != nil || !diagnosticArtifactMatches(record, request) || digest != ref.Digest || len(raw) != ref.Size {
		return nil, errDiagnosticArtifact
	}
	return raw, nil
}

func (p *diagnosticArtifactProvider) Acknowledge(ctx context.Context, request sandboxdiagnostic.Request, ref sandboxdiagnostic.ArtifactRef, receipt sandboxdiagnostic.Receipt) error {
	journal, err := p.open(ctx, request)
	if err != nil {
		return err
	}
	defer func() { _ = journal.Close() }()
	if _, err = diagnosticArtifactBody(journal, request, ref); err != nil {
		return err
	}
	if receipt.Digest != ref.Digest {
		return errDiagnosticArtifact
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := journal.Acknowledge(ref.ExecutionID, ref.Phase, receipt.Digest); err != nil {
		return errDiagnosticArtifact
	}
	return nil
}

func diagnosticArtifactMatches(record codemode.Record, request sandboxdiagnostic.Request) bool {
	var identity diagnosticArtifactIdentity
	return json.Unmarshal([]byte(record.Identity), &identity) == nil && identity.SessionID != "" &&
		identity.UserID == request.UserID && identity.DelegationID == request.DelegationID && identity.ContextID == request.ContextID &&
		identity.Target == request.Target && identity.Origin != nil && request.Origin != nil && *identity.Origin == *request.Origin
}
