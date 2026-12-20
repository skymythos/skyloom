package storage

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"testing"
)

func TestShouldPurgeBindingMatchesRemovedPlatformAssetsOnly(t *testing.T) {
	t.Parallel()
	block, err := aes.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	store := &Postgres{cipher: aead}
	seal := func(key string, rev uint64, raw string) gatewayBindingRecord {
		nonce := make([]byte, aead.NonceSize())
		_, _ = rand.Read(nonce)
		return gatewayBindingRecord{
			key:        key,
			revision:   rev,
			ciphertext: aead.Seal(nonce, nonce, []byte(raw), recordAAD(key, rev)),
		}
	}

	for _, assetID := range []string{
		"9597f447-5234-5fea-8a12-3d9d37e1a473",
		"39ddcae2-2f06-5d16-bc3c-822c13fb0379",
		"025adb25-63d5-5515-b072-85c21752cf75",
	} {
		payload, _ := json.Marshal(map[string]any{"binding": map[string]any{"assetId": assetID}})
		if !store.shouldPurgeBinding(seal("binding:dead-"+assetID, 1, string(payload))) {
			t.Fatalf("expected removed asset %s to be purged", assetID)
		}
	}

	for _, assetID := range []string{
		"492a148e-c2e3-5405-a507-afee33d91581", // context7
		"e158fae6-7c95-52d3-bb21-72f87fb98cd4", // github
	} {
		payload, _ := json.Marshal(map[string]any{"binding": map[string]any{"assetId": assetID}})
		if store.shouldPurgeBinding(seal("binding:keep-"+assetID, 1, string(payload))) {
			t.Fatalf("official preset %s was falsely flagged for purge", assetID)
		}
	}
	if store.shouldPurgeBinding(gatewayBindingRecord{key: "binding:bad", revision: 1, ciphertext: []byte("corrupt")}) {
		t.Fatal("corrupt record was flagged for purge")
	}
	if store.shouldPurgeBinding(seal("binding:not-json", 1, "{not-json")) {
		t.Fatal("non-json record was flagged for purge")
	}
}
