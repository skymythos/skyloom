package customconnector

import (
	"context"
	"time"
)

type ServiceImpl = service

var (
	ValidNotificationOrigins = validNotificationOrigins
	CredentialAAD            = credentialAAD
	ValidPublicBaseURL       = validPublicBaseURL
	CloneStrings             = cloneStrings
)

func Now(s *service) time.Time { return s.now() }

func SetNow(s *service, fn func() time.Time) { s.now = fn }

func GetRepository(s *service) Repository { return s.repository }

func GetCipher(s *service) SecretCipher { return s.cipher }

func SetCipher(s *service, c SecretCipher) { s.cipher = c }

func GetExchanger(s *service) OAuthExchanger { return s.exchanger }

func SetExchanger(s *service, e OAuthExchanger) { s.exchanger = e }

func UnwrapGrant(ctx context.Context, s *service, record AuthorizationRecord) (TokenGrant, error) {
	return s.unwrapGrant(ctx, record)
}
