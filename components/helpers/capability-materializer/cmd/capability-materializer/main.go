// capability-materializer downloads and verifies immutable Skill bundles into
// the Task-owned capability volume before the runner starts.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/capabilitybundle"
	"github.com/SkyMythos-ai/fusion-harness/libraries/platform/safehttp"
	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/lifecycle"
)

const (
	defaultCapabilityRoot = "/var/lib/fusion/capabilities"
	maxBundleBytes        = skillbundle.DefaultMaxTotalBytes
)

func main() {
	if err := run(context.Background(), os.Getenv, httpClient()); err != nil {
		slog.Error("materialize capabilities", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, getenv func(string) string, client *http.Client) error {
	var lock sandbox.CapabilityLock
	if err := json.Unmarshal([]byte(getenv("FUSION_CAPABILITY_LOCK_JSON")), &lock); err != nil {
		return fmt.Errorf("decode capability lock: %w", err)
	}
	if err := sandbox.ValidateCapabilityLock(lock); err != nil {
		return fmt.Errorf("validate capability lock: %w", err)
	}
	root := strings.TrimSpace(getenv("FUSION_CAPABILITY_ROOT"))
	if root == "" {
		root = defaultCapabilityRoot
	}
	if !filepath.IsAbs(root) {
		return errors.New("capability root must be absolute")
	}
	if err := os.MkdirAll(filepath.Join(root, "skills"), 0o750); err != nil {
		return fmt.Errorf("create capability root: %w", err)
	}
	for _, skill := range lock.Skills {
		if err := materializeSkill(ctx, client, root, skill, getenv("FUSION_CAPABILITY_DOWNLOAD_TOKEN")); err != nil {
			if !skill.Required {
				slog.Warn("optional Skill materialization failed", "skill", skill.ID, "version", skill.Version, "error", err)
				continue
			}
			return fmt.Errorf("materialize required Skill %s@%s: %w", skill.ID, skill.Version, err)
		}
	}
	return nil
}

func materializeSkill(ctx context.Context, client *http.Client, root string, skill sandbox.SkillBundleLock, token string) error {
	tempArchive, err := os.CreateTemp(root, ".bundle-*.zip")
	if err != nil {
		return err
	}
	archivePath := tempArchive.Name()
	defer func() { _ = os.Remove(archivePath) }()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, skill.DownloadURL, nil)
	if err != nil {
		_ = tempArchive.Close()
		return err
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		_ = tempArchive.Close()
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		_ = tempArchive.Close()
		return fmt.Errorf("registry returned HTTP %d", response.StatusCode)
	}
	hash := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(tempArchive, hash), io.LimitReader(response.Body, maxBundleBytes+1))
	closeErr := tempArchive.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written > maxBundleBytes {
		return errors.New("bundle exceeds compressed size limit")
	}
	actualDigest := "sha256:" + hex.EncodeToString(hash.Sum(nil))
	if actualDigest != skill.Digest {
		return fmt.Errorf("bundle digest mismatch: got %s", actualDigest)
	}
	destination := filepath.Join(root, "skills", filepath.FromSlash(skill.ID), skill.Version)
	parent := filepath.Dir(destination)
	if err := os.MkdirAll(parent, 0o750); err != nil {
		return err
	}
	tempDir, err := os.MkdirTemp(parent, ".materializing-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tempDir) }()
	if err := extractBundle(archivePath, tempDir); err != nil {
		return err
	}
	for _, required := range []string{skill.EntryPoint} {
		info, err := os.Lstat(filepath.Join(tempDir, filepath.FromSlash(required)))
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("bundle required file %q is missing or not regular", required)
		}
	}
	if _, err := os.Stat(destination); err == nil {
		return errors.New("skill destination already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Rename(tempDir, destination)
}

func extractBundle(archivePath, destination string) error {
	archive, err := os.ReadFile(archivePath)
	if err != nil {
		return err
	}
	compiler, err := skillbundle.New(skillbundle.DefaultLimits)
	if err != nil {
		return err
	}
	_, err = compiler.Extract(archive, destination)
	return err
}

func httpClient() *http.Client {
	client := safehttp.NewWithHeaderTimeout(45*time.Second, 30*time.Second, false)
	client.CheckRedirect = func(request *http.Request, via []*http.Request) error {
		if len(via) == 0 {
			return nil
		}
		original := via[0].URL
		if !sameAuthority(original, request.URL) {
			return errors.New("capability download redirect changed authority")
		}
		return nil
	}
	return client
}

func sameAuthority(left, right *url.URL) bool {
	return left != nil && right != nil && strings.EqualFold(left.Scheme, right.Scheme) && strings.EqualFold(left.Host, right.Host)
}
