// Package systemskills exposes the built-in Fusion System Skill payloads.
//
// Built-in Fusion Skills are embedded directly from builtin/ via go:embed.
// Official Lark Skills are pinned, unmodified assets under official-lark/v1.0.98.
package systemskills

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// File is one materializable file in a System Skill bundle. Executable records
// the source file's executable permission.
type File struct {
	Path       string
	Content    []byte
	Executable bool
}

// Bundle is a versioned, integrity-addressed System Skill payload.
type Bundle struct {
	Name    string
	Version string
	Digest  string
	Files   []File
}

// Bundles returns independent copies of the embedded built-in bundles.
func Bundles() []Bundle {
	all := append(append([]Bundle(nil), builtinDefaultBundles()...), officialLarkBundles()...)
	result := make([]Bundle, len(all))
	for index, bundle := range all {
		result[index] = bundle
		result[index].Files = make([]File, len(bundle.Files))
		for fileIndex, file := range bundle.Files {
			result[index].Files[fileIndex] = file
			result[index].Files[fileIndex].Content = append([]byte(nil), file.Content...)
		}
	}
	return result
}

func bundleDigest(bundle Bundle) string {
	hash := sha256.New()
	writeDigestField(hash, []byte(bundle.Name))
	writeDigestField(hash, []byte(bundle.Version))
	for _, file := range bundle.Files {
		writeDigestField(hash, []byte(file.Path))
		if file.Executable {
			writeDigestField(hash, []byte{1})
		} else {
			writeDigestField(hash, []byte{0})
		}
		writeDigestField(hash, file.Content)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func writeDigestField(hash interface{ Write([]byte) (int, error) }, value []byte) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(value)))
	_, _ = hash.Write(length[:])
	_, _ = hash.Write(value)
}
