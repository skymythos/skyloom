package enterpriseconnector

import "time"

type (
	LoginChallengeOutcome = loginChallengeOutcome
	LoginChallengeRecord  = loginChallengeRecord
)

type loginChallengeOutcome struct {
	Token     tokenEnvelope
	ExpiresAt time.Time
	UserID    string
	ReturnTo  string
}

type loginChallengeRecord struct {
	ID               string
	BrowserNonceHash []byte
	OAuthStateHash   []byte
	Outcome          loginChallengeOutcome
	State            LoginChallengeState
	CreatedAt        time.Time
	ExpiresAt        time.Time
	AuthorizedAt     *time.Time
	CanceledAt       *time.Time
	CompletedAt      *time.Time
}
