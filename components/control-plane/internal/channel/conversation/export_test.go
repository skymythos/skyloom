package conversation

import (
	"context"
	"time"
)

const (
	ReplyTextChatDisabled       = replyTextChatDisabled
	ReplyTextPrincipalForbidden = replyTextPrincipalForbidden
	FailureReplyLimit           = failureReplyLimit
	FlowTextLimit               = flowTextLimit
	FlowArtifactLimit           = flowArtifactLimit
	ProgressThrottle            = progressThrottle
)

var (
	RejectionError     = rejectionError
	IsRejection        = isRejection
	CardActionKey      = cardActionKey
	FlowCompletionView = flowCompletionView
)

func SetIdentities(a *Application, resolver ExternalIdentityResolver) {
	a.identities = resolver
}

func ApplicationRepository(a *CardActions) Repository {
	return a.application.repository
}

func RunOnceCardActions(ctx context.Context, a *CardActions) error {
	return a.runOnce(ctx)
}

func SetRelayNow(r *ProgressRelay, fn func() time.Time) {
	r.now = fn
}
