package workspacegit

import (
	"archive/tar"
	"bufio"
	"crypto/sha1" //nolint:gosec // Git SHA-1 repositories define blob identifiers with this hash.
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/SkyMythos-ai/fusion-harness/libraries/sandbox/workspacesync"
)

const gitWorkspaceSymlink = "link:"

func ValidateArchiveEntry(hdr *tar.Header, rel, clean string, baseline map[string]string) error {
	if hdr.Typeflag == tar.TypeDir {
		return nil
	}
	if !validGitWorkspacePath(rel, clean) {
		return errors.New("unsupported path in Git workspace archive")
	}
	if reference, link := strings.CutPrefix(baseline[rel], gitWorkspaceSymlink); link {
		return verifyWorkspaceArchiveLink(hdr, rel, reference, baseline)
	}
	if hdr.Typeflag == tar.TypeReg || workspacesync.IsWorkspaceArchiveExcluded(rel) {
		return nil
	}
	for tracked := range baseline {
		if tracked == rel || strings.HasPrefix(tracked, rel+"/") {
			return errors.New("unsupported file type replaces Git workspace baseline")
		}
	}
	return nil
}

func validGitWorkspacePath(rel, clean string) bool {
	return clean != "" && clean == rel && utf8.ValidString(rel)
}

func verifyWorkspaceArchiveLink(hdr *tar.Header, rel, reference string, baseline map[string]string) error {
	if hdr.Typeflag != tar.TypeSymlink || gitWorkspaceLinkSHA(reference, hdr.Linkname) != reference {
		return errors.New("unsupported change to tracked Git workspace link")
	}
	delete(baseline, rel)
	return nil
}

func gitWorkspaceLinkSHA(reference, target string) string {
	digest := sha256.New()
	if len(reference) == sha1.Size*2 {
		digest = sha1.New() //nolint:gosec // Compare Git blob IDs from existing SHA-1 repositories.
	}
	_, _ = fmt.Fprintf(digest, "blob %d\x00%s", len(target), target)
	return hex.EncodeToString(digest.Sum(nil))
}

func DeletedPaths(baseline map[string]string, files []workspacesync.LocalFile) ([]string, error) {
	for _, file := range files {
		delete(baseline, file.RelPath)
	}
	deleted := make([]string, 0, len(baseline))
	for rel, objectID := range baseline {
		if strings.HasPrefix(objectID, gitWorkspaceSymlink) {
			return nil, errors.New("tracked Git workspace link is missing from snapshot")
		}
		deleted = append(deleted, rel)
	}
	return deleted, nil
}

func BundleRevision(bundle io.Reader) (string, error) {
	header := bufio.NewScanner(io.LimitReader(bundle, 64<<10))
	if !header.Scan() || (header.Text() != "# v2 git bundle" && header.Text() != "# v3 git bundle") {
		return "", errors.New("invalid workspace Git bundle header")
	}
	return scanWorkspaceBundleHEAD(header)
}

func scanWorkspaceBundleHEAD(header *bufio.Scanner) (string, error) {
	var revision string
	for header.Scan() {
		if header.Text() == "" {
			if revision != "" {
				return revision, nil
			}
			break
		}
		rev, ok := strings.CutSuffix(header.Text(), " HEAD")
		if !ok {
			continue
		}
		if !workspacesync.ValidGitObjectID(rev) || revision != "" {
			return "", errors.New("workspace Git bundle HEAD is unavailable or ambiguous")
		}
		revision = rev
	}
	return "", errors.New("workspace Git bundle HEAD is unavailable or ambiguous")
}

func ParseBaseline(revision, raw string) (map[string]string, error) {
	baseline := make(map[string]string)
	for raw != "" {
		entry, rest, terminated := strings.Cut(raw, "\x00")
		if !terminated {
			return nil, errors.New("invalid Git workspace baseline inventory")
		}
		raw = rest
		rel, objectID, err := parseWorkspaceGitTreeEntry(entry, len(revision))
		if err != nil {
			return nil, err
		}
		if rel == "" {
			continue
		}
		if baseline[rel] != "" {
			return nil, errors.New("duplicate path in Git workspace baseline")
		}
		baseline[rel] = objectID
	}
	return baseline, nil
}

func parseWorkspaceGitTreeEntry(entry string, objectIDLength int) (string, string, error) {
	meta, rel, ok := strings.Cut(entry, "\t")
	fields := strings.Fields(meta)
	if !ok || len(fields) != 3 || len(fields[2]) != objectIDLength || !workspacesync.ValidGitObjectID(fields[2]) {
		return "", "", errors.New("invalid Git workspace baseline inventory")
	}
	if !trackedWorkspaceType(fields[0]) || workspacesync.IsWorkspaceArchiveExcluded(rel) {
		return "", "", nil
	}
	clean, _ := workspacesync.CleanRelativePath(rel)
	if !validGitWorkspacePath(rel, clean) || fields[1] != "blob" {
		return "", "", errors.New("unsupported path or object in Git workspace baseline")
	}
	if fields[0] == "120000" {
		return rel, gitWorkspaceSymlink + fields[2], nil
	}
	return rel, fields[2], nil
}

func trackedWorkspaceType(mode string) bool {
	switch mode {
	case "100644", "100755", "120000":
		return true
	default:
		return false
	}
}

var checkoutAttributes = []string{"eol", "working-tree-encoding", "filter", "ident", "crlf"}

func CheckoutArguments(revision string, paths []string) []string {
	args := []string{"--no-replace-objects", "check-attr", "--source=" + revision, "-z"}
	args = append(args, checkoutAttributes...)
	return append(append(args, "--"), paths...)
}

func VerifyCheckoutAttributes(paths []string, raw string) error {
	fields := strings.Split(raw, "\x00")
	if len(fields) != len(paths)*len(checkoutAttributes)*3+1 || fields[len(fields)-1] != "" {
		return errors.New("incomplete Git checkout attributes")
	}
	for _, rel := range paths {
		for _, attr := range checkoutAttributes {
			if fields[0] != rel || fields[1] != attr || !rawCheckoutAttribute(attr, fields[2]) {
				return errors.New("cannot verify unmodified Git checkout bytes for deleted file")
			}
			fields = fields[3:]
		}
	}
	return nil
}

func rawCheckoutAttribute(attr, value string) bool {
	return value == "unspecified" || value == "unset" || (attr == "eol" && value == "lf") || (attr == "crlf" && value == "input")
}
