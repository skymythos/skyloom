package sandboxidentity

import (
	"bytes"
	"strings"
	"testing"
)

func TestCSRProofKnownVectorAndIdentityBinding(t *testing.T) {
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i)
	}
	identity := Identity{Kind: "task", ID: "job-1", Generation: 2}
	csr := []byte("csr-body\n")
	proof, err := CSRProof(key, identity, csr)
	if err != nil {
		t.Fatal(err)
	}
	// 独立 Python hmac 向量，固定规范 URI、一个换行及原始 CSR，防止两端共同改变协议后自证。
	const want = "af4355544c3208febc28432931146d568a254affd372ad0ca7cd320b241e90be"
	if proof != want || !VerifyCSRProof(key, identity, csr, proof) {
		t.Fatalf("wrong CSR proof: %q", proof)
	}
	old := identity
	old.Generation--
	other := identity
	other.ID = "other"
	for _, tc := range []struct {
		name     string
		key      []byte
		identity Identity
		csr      []byte
		proof    string
	}{
		{"wrong key", bytes.Repeat([]byte{1}, 32), identity, csr, proof},
		{"old generation", key, old, csr, proof},
		{"other identity", key, other, csr, proof},
		{"changed CSR", key, identity, []byte("different-key\n"), proof},
		{"removed final newline", key, identity, []byte("csr-body"), proof},
		{"short key", key[:16], identity, csr, proof},
		{"missing proof", key, identity, csr, ""},
		{"invalid hex", key, identity, csr, strings.Repeat("z", 64)},
		{"wrong MAC", key, identity, csr, strings.Repeat("0", 64)},
		{"invalid identity", key, Identity{}, csr, proof},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if VerifyCSRProof(tc.key, tc.identity, tc.csr, tc.proof) {
				t.Fatal("accepted invalid proof")
			}
		})
	}
	if _, err := CSRProof(nil, identity, csr); err == nil {
		t.Fatal("accepted short proof key")
	}
	if _, err := CSRProof(key, Identity{}, csr); err == nil {
		t.Fatal("accepted invalid proof identity")
	}
}

func TestObservedCSRProofCannotAuthorizeDifferentPublicKey(t *testing.T) {
	fixture := newTLSFixture(t)
	victim := newTestRuntime(t, fixture.identity, fixture.root)
	attacker := newTestRuntime(t, fixture.identity, fixture.root)
	victimCSR := runtimeCSR(t, victim)
	attackerCSR := runtimeCSR(t, attacker)
	observedProof, err := CSRProof(testBootstrapKey(), fixture.identity, victimCSR)
	if err != nil {
		t.Fatal(err)
	}
	if VerifyCSRProof(testBootstrapKey(), fixture.identity, attackerCSR, observedProof) {
		t.Fatal("observed proof authorized a different private key")
	}
}
