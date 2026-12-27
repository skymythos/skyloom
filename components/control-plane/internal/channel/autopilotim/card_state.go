package autopilotim

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/agents/autopilot"
	"github.com/SkyMythos-ai/fusion-harness/components/control-plane/internal/execution/managed"
	"github.com/SkyMythos-ai/fusion-harness/libraries/im/imgateway"
)

const maxTrackedCards = 1024

type cardRecord struct {
	sendMu sync.Mutex
	mu     sync.Mutex

	ReplyID          string
	ConnectionID     string
	Provider         string
	ExternalScope    string
	ExternalBotID    string
	WorkspaceID      string
	AgentID          string
	SessionID        string
	ChatID           string
	ChatType         imgateway.ChatType
	ThreadKey        string
	ReplyToMessageID string
	Threaded         bool
	CallbackRequestID string
	PromptText        string

	OriginOpenID    string
	OriginUnionID   string
	OriginTenantKey string

	AgentName string
	Model     string
	TurnID    string

	GroupID      string
	ManagedRunID string
	TurnSeq      int
	ActorID      string
	Attribution  *autopilot.GroupCredentialAttribution

	AssistantVersion     uint64
	Delivery             json.RawMessage
	ExternalMessageID    string
	ApprovalID           string
	ApprovalWaitRevision uint64

	BaseUsage           managed.ModelUsage
	BaseActiveElapsedMs int64
	PriorActiveMs       int64
	PhaseStartedAt      time.Time
	Tracker             *acpStreamTracker

	Active    bool
	UpdatedAt time.Time
}

func (r *cardRecord) nextVersion() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.AssistantVersion++
	return r.AssistantVersion
}

func (r *cardRecord) beginPhase(now time.Time) {
	r.mu.Lock()
	r.PhaseStartedAt = now
	r.Active = true
	r.UpdatedAt = now
	r.mu.Unlock()
}

func (r *cardRecord) freezePhase(now time.Time) {
	r.mu.Lock()
	if !r.PhaseStartedAt.IsZero() && now.After(r.PhaseStartedAt) {
		r.PriorActiveMs += now.Sub(r.PhaseStartedAt).Milliseconds()
	}
	r.PhaseStartedAt = time.Time{}
	r.UpdatedAt = now
	r.mu.Unlock()
}

func (r *cardRecord) activeElapsedMs(now time.Time, runActiveMs int64) int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if runActiveMs > r.BaseActiveElapsedMs {
		return runActiveMs - r.BaseActiveElapsedMs
	}
	elapsed := r.PriorActiveMs
	if !r.PhaseStartedAt.IsZero() && now.After(r.PhaseStartedAt) {
		elapsed += now.Sub(r.PhaseStartedAt).Milliseconds()
	}
	return elapsed
}

func (r *cardRecord) setApproval(approvalID string, waitRev uint64) {
	r.mu.Lock()
	r.ApprovalID = approvalID
	r.ApprovalWaitRevision = waitRev
	r.mu.Unlock()
}

func (r *cardRecord) clearApproval() {
	r.mu.Lock()
	r.ApprovalID = ""
	r.ApprovalWaitRevision = 0
	r.mu.Unlock()
}

func (r *cardRecord) markInactive(now time.Time) {
	r.mu.Lock()
	r.Active = false
	r.PhaseStartedAt = time.Time{}
	r.UpdatedAt = now
	r.mu.Unlock()
}

func (r *cardRecord) hasExternalMessage() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.TrimSpace(r.ExternalMessageID) != ""
}

func (r *cardRecord) externalMessageID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.TrimSpace(r.ExternalMessageID)
}

func (r *cardRecord) buildReply(text string, streaming bool, state string, answerActions bool, confirmation *imgateway.AssistantConfirmationView, insights *imgateway.AssistantInsights) imgateway.Reply {
	r.mu.Lock()
	defer r.mu.Unlock()
	version := max(r.AssistantVersion, 1)
	var answer *imgateway.AnswerView
	if state == "completed" {
		answer = &imgateway.AnswerView{
			Agent:         r.AgentName,
			Model:         r.Model,
			State:         "completed",
			CanRegenerate: true,
		}
	}
	return imgateway.Reply{
		PlainText:         false,
		ID:                r.ReplyID,
		Provider:          r.Provider,
		TenantID:          r.ExternalScope,
		ChatID:            r.ChatID,
		ChatType:          r.ChatType,
		ReplyTo:           r.ReplyToMessageID,
		Threaded:          r.Threaded,
		Text:              text,
		Streaming:         streaming,
		Revision:          int64(min(version, math.MaxInt64)),
		Delivery:          append(json.RawMessage(nil), r.Delivery...),
		ExternalMessageID: r.ExternalMessageID,
		AnswerActions:     answerActions,
		View: &imgateway.ConversationView{
			Answer: answer,
			Assistant: &imgateway.AssistantTurnView{
				TurnID:       r.TurnID,
				Version:      version,
				State:        state,
				Confirmation: confirmation,
				Insights:     insights,
			},
		},
		ConnectionID:      r.ConnectionID,
		ManagedAgentID:    r.AgentID,
		ExternalScope:     r.ExternalScope,
		ExternalBotID:     r.ExternalBotID,
		BindingGeneration: 1,
		InboundRequestID:  r.CallbackRequestID,
	}
}

// cardStore 保存活动与近期的托管 Agent IM 卡片状态，并实现 imgateway.ReplyDeliveryStore。
// 锁顺序约定：始终允许在持有 cardRecord.sendMu 期间短暂获取 cardStore.mu / cardRecord.mu；
// SaveReplyDelivery 绝不获取 cardRecord.sendMu，避免与 SendBotReply 死锁。
type cardStore struct {
	mu        sync.Mutex
	byKey     map[string]*cardRecord
	byMessage map[string]string
	order     []string
}

func newCardStore() *cardStore {
	return &cardStore{
		byKey:     make(map[string]*cardRecord),
		byMessage: make(map[string]string),
	}
}

func cardStoreKey(connID, replyID string) string {
	return connID + "\x00" + replyID
}

func (s *cardStore) put(rec *cardRecord) {
	if s == nil || rec == nil {
		return
	}
	key := cardStoreKey(rec.ConnectionID, rec.ReplyID)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.byKey[key]; !exists {
		s.evictIfNeededLocked()
		s.order = append(s.order, key)
	}
	s.byKey[key] = rec
	if rec.ExternalMessageID != "" {
		s.byMessage[cardStoreKey(rec.ConnectionID, rec.ExternalMessageID)] = key
	}
}

func (s *cardStore) evictIfNeededLocked() {
	for len(s.byKey) >= maxTrackedCards && len(s.order) > 0 {
		victimIdx := s.pickEvictionVictimLocked()
		victimKey := s.order[victimIdx]
		s.order = append(s.order[:victimIdx], s.order[victimIdx+1:]...)
		if rec := s.byKey[victimKey]; rec != nil {
			rec.mu.Lock()
			msgID, connID := rec.ExternalMessageID, rec.ConnectionID
			rec.mu.Unlock()
			if msgID != "" {
				delete(s.byMessage, cardStoreKey(connID, msgID))
			}
		}
		delete(s.byKey, victimKey)
	}
}

func (s *cardStore) pickEvictionVictimLocked() int {
	for i, k := range s.order {
		if s.isCardEvictable(s.byKey[k]) {
			return i
		}
	}
	return 0
}

func (s *cardStore) isCardEvictable(rec *cardRecord) bool {
	if rec == nil {
		return true
	}
	rec.mu.Lock()
	evictable := !rec.Active && rec.ApprovalID == ""
	rec.mu.Unlock()
	return evictable
}

func (s *cardStore) getByReplyOrMessage(connID, replyID, messageID string) *cardRecord {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if replyID != "" {
		if rec := s.byKey[cardStoreKey(connID, replyID)]; rec != nil {
			return rec
		}
	}
	if messageID != "" {
		if key, ok := s.byMessage[cardStoreKey(connID, messageID)]; ok {
			return s.byKey[key]
		}
	}
	return nil
}

func (s *cardStore) findPendingApproval(connID, sessionID, approvalID string) *cardRecord {
	if s == nil || sessionID == "" || approvalID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range slices.Backward(s.order) {
		rec := s.byKey[key]
		if rec == nil {
			continue
		}
		rec.mu.Lock()
		matched := rec.ConnectionID == connID && rec.SessionID == sessionID && rec.ApprovalID == approvalID
		rec.mu.Unlock()
		if matched {
			return rec
		}
	}
	return nil
}

func (s *cardStore) SaveReplyDelivery(_ context.Context, reply imgateway.Reply, raw json.RawMessage) error {
	if s == nil {
		return nil
	}
	connID := reply.ConnectionID
	key := cardStoreKey(connID, reply.ID)
	s.mu.Lock()
	rec := s.byKey[key]
	if rec == nil {
		s.mu.Unlock()
		return nil
	}
	if msgID := strings.TrimSpace(reply.ExternalMessageID); msgID != "" {
		s.byMessage[cardStoreKey(connID, msgID)] = key
	}
	s.mu.Unlock()

	rec.mu.Lock()
	rec.Delivery = append(json.RawMessage(nil), raw...)
	if msgID := strings.TrimSpace(reply.ExternalMessageID); msgID != "" {
		rec.ExternalMessageID = msgID
	}
	rec.UpdatedAt = time.Now().UTC()
	rec.mu.Unlock()
	return nil
}
