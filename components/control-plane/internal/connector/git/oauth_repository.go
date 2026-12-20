package gitconnector

import (
	"context"
	"time"
)

type (
	OAuthConfigRecord      = oauthConfigRecord
	OAuthTransactionRecord = oauthTransactionRecord
)

type oauthConfigRecord struct {
	ConnectorID, ClientID, Ciphertext, WrappedDEK, KeyVersion string
	Revision                                                  uint64
	UpdatedAt                                                 time.Time
}
type oauthTransactionRecord struct {
	StateHash, ConnectorID, UserID, Ciphertext, WrappedDEK, KeyVersion, ReturnTo, RedirectURI string
	ConnectorRevision, ConfigRevision, CredentialRevision                                     uint64
	ExpiresAt                                                                                 time.Time
}
type oauthRepository interface {
	GetOAuthConfig(context.Context, string) (oauthConfigRecord, error)
	SaveOAuthConfig(context.Context, oauthConfigRecord, uint64) (oauthConfigRecord, error)
	SaveOAuthTransaction(context.Context, oauthTransactionRecord) error
	TakeOAuthTransaction(context.Context, string, string) (oauthTransactionRecord, error)
	CompleteOAuthCredential(context.Context, oauthTransactionRecord, encryptedCredential) (encryptedCredential, error)
	MutateOAuthCredential(context.Context, Connector, uint64, encryptedCredential, func(encryptedCredential) (encryptedCredential, error)) (encryptedCredential, error)
}
