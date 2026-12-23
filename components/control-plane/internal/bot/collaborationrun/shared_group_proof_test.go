package collaborationrun

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/identity"
)

func TestRootProofAllowsOnlyAttestedPlatformGroupContext(t *testing.T) {
	now := time.Now().UTC()
	p := identity.Principal{SubjectID: "owner"}
	q := RootProofRequest{Source: SourceWebTurn, WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn"}
	digest := strings.Repeat("a", 64)
	proof := RootProof{Source: SourceWebTurn, HumanRequest: true, RootRequestKey: "group-web:key", OwnerUserID: "owner", OrganizationID: "org", WorkspaceID: "ws", ConversationID: "conv", TurnID: "turn", MessageID: "message", CoordinatorID: "assistant", Project: ProjectRef{Authority: ProjectConversationWorkspace, ID: "conv"}, Audience: Audience{Kind: AudienceGroup, ID: "group"}, ProofDigest: "proof", ObservedAt: now, SharedGroup: &SharedGroupProof{Verified: true, MemberVerified: true, GroupChatID: "group", TopicID: "topic", SnapshotID: digest, SnapshotDigest: digest, CutoffSeq: 3}}
	if err := proof.validate(p, q, now, time.Minute); err != nil {
		t.Fatalf("attested shared context denied: %v", err)
	}
	for _, mutate := range []func(*RootProof){
		func(v *RootProof) { v.SharedGroup = nil },
		func(v *RootProof) { v.SharedGroup.Verified = false },
		func(v *RootProof) { v.SharedGroup.GroupChatID = "other" },
		func(v *RootProof) { v.SharedGroup.SnapshotDigest = strings.Repeat("z", 64) },
		func(v *RootProof) { v.SharedGroup.SnapshotID = "other" },
		func(v *RootProof) { v.SharedGroup.CutoffSeq = 0 },
		func(v *RootProof) { v.IM = &IMEvidence{SenderVerified: true} },
	} {
		copy := proof
		shared := *proof.SharedGroup
		copy.SharedGroup = &shared
		mutate(&copy)
		if err := copy.validate(p, q, now, time.Minute); !errors.Is(err, ErrGroupProofRequired) {
			t.Fatalf("invalid shared proof accepted: %v", err)
		}
	}
}

func TestRootProofRejectsNewShareContinuation(t *testing.T) {
	now := time.Now().UTC()
	principal := identity.Principal{SubjectID: "owner"}
	request := RootProofRequest{Source: SourceShareContinuation, WorkspaceID: "ws", ConversationID: "group", TurnID: "share-id"}
	proof := RootProof{Source: SourceShareContinuation, HumanRequest: true, RootRequestKey: "share:share-id", OwnerUserID: "owner", OrganizationID: "org", WorkspaceID: "ws", ConversationID: "group", TurnID: "share-id", MessageID: "share-id", CoordinatorID: "assistant", Project: ProjectRef{Authority: ProjectConversationWorkspace, ID: "group"}, Audience: Audience{Kind: AudienceGroup, ID: "audience"}, ProofDigest: "proof", ObservedAt: now, Group: &GroupProof{Verified: true, MemberVerified: true, ExternalChatID: "audience"}}
	if err := proof.validate(principal, request, now, time.Minute); !errors.Is(err, ErrRootAuthorityRejected) {
		t.Fatalf("share continuation still admitted: %v", err)
	}
}
