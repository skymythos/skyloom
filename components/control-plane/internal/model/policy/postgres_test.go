package modelpolicy

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestMapInsertModelPolicyError(t *testing.T) {
	t.Parallel()
	if err := mapInsertModelPolicyError(&pgconn.PgError{Code: "23505"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("23505 mapped to %v, want ErrConflict", err)
	}
	fkErr := &pgconn.PgError{Code: "23503", Message: "foreign key violation"}
	if err := mapInsertModelPolicyError(fkErr); errors.Is(err, ErrConflict) || !errors.Is(err, fkErr) {
		t.Fatalf("23503 mapped to %v, want original error", err)
	}
	otherErr := errors.New("connection reset")
	if err := mapInsertModelPolicyError(otherErr); errors.Is(err, ErrConflict) || !errors.Is(err, otherErr) {
		t.Fatalf("generic error mapped to %v, want original error", err)
	}
}
