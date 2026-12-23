package capabilityprovisioner

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

// 单独签发的令牌由下载入口按同一密钥校验，只覆盖给定的摘要。
func TestSignDownloadTokenIsAcceptedByTheDownloadEndpoint(t *testing.T) {
	provisioner, _ := newProvisioner(t, standardDefinitions())
	digest := strings.Repeat("a", 64)
	token, err := SignDownloadToken(bytes.Repeat([]byte("k"), 32), "automation-run", []string{digest}, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	payload, err := provisioner.verifyDownloadToken(token)
	if err != nil || payload.TaskID != "automation-run" || len(payload.Digests) != 1 || payload.Digests[0] != digest {
		t.Fatal(payload, err)
	}
	other, _ := SignDownloadToken(bytes.Repeat([]byte("x"), 32), "automation-run", []string{digest}, time.Now().Add(time.Minute))
	if _, err = provisioner.verifyDownloadToken(other); !errors.Is(err, ErrUnauthorizedDownload) {
		t.Fatal(err)
	}
	for _, key := range [][]byte{[]byte("short"), nil} {
		if _, err = SignDownloadToken(key, "run", []string{digest}, time.Now()); !errors.Is(err, ErrInvalidConfig) {
			t.Fatal(err)
		}
	}
	if _, err = SignDownloadToken(bytes.Repeat([]byte("k"), 32), "run", nil, time.Now()); !errors.Is(err, ErrInvalidConfig) {
		t.Fatal(err)
	}
}
