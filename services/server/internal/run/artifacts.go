package run

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/whippet/whippet/services/server/internal/author"
	"github.com/whippet/whippet/services/server/internal/core"
)

const MaxArtifactBytes int64 = 64 << 20
const MaxScreenshotBytes int64 = 10 << 20
const MaxScreenshotTotalBytes int64 = 64 << 20
const MaxScreenshotCount = 32
const MaxMarkdownBytes int64 = 1 << 20
const MaxEvidenceTotalBytes int64 = 128 << 20
const MaxEvidenceCount = 32

func checkEvidenceQuota(count, total, size int64) error {
	if count >= MaxEvidenceCount || total+size > MaxEvidenceTotalBytes {
		return fmt.Errorf("%w: ZIP/MD quota exceeds 32 files or 128 MiB per run", core.ErrInvalid)
	}
	return nil
}

func checkScreenshotQuota(count, total, size int64) error {
	if count >= MaxScreenshotCount || size > MaxScreenshotBytes || total+size > MaxScreenshotTotalBytes {
		return fmt.Errorf("%w: PNG quota exceeds 32 files or 64 MiB per run (10 MiB per file)", core.ErrInvalid)
	}
	return nil
}

func ArtifactLimit(name string) int64 {
	if name == "author.json" {
		return MaxAuthorArtifactBytes
	}
	if name == CustomReportIndex {
		return MaxCustomReportIndexBytes
	}
	if IsScreenshotArtifact(name) {
		return MaxScreenshotBytes
	}
	if IsEvidenceArtifact(name) && strings.HasSuffix(name, ".md") {
		return MaxMarkdownBytes
	}
	return MaxArtifactBytes
}

func ArtifactContentType(name string) string {
	switch {
	case name == "report.html" || name == CustomReportHTML:
		return "text/html; charset=utf-8"
	case IsScreenshotArtifact(name):
		return "image/png"
	case IsEvidenceArtifact(name) && strings.HasSuffix(name, ".zip"):
		return "application/zip"
	case IsEvidenceArtifact(name):
		return "text/markdown; charset=utf-8"
	default:
		return "application/json"
	}
}

// ArtifactStorage keeps HTTP and metadata handling independent of the local filesystem.
type ArtifactStorage interface {
	Save(string, string, string, io.Reader) (Artifact, error)
	Open(string) (*os.File, error)
}

// LocalArtifacts must be owned exclusively by the server OS user.
type LocalArtifacts struct{ root string }

func NewLocalArtifacts(root string) (*LocalArtifacts, error) {
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	return &LocalArtifacts{root: abs}, nil
}

func (s *LocalArtifacts) Save(runID, attemptID, name string, body io.Reader) (Artifact, error) {
	return s.saveWithLimit(runID, attemptID, name, body, ArtifactLimit(name))
}

func (s *LocalArtifacts) saveWithLimit(runID, attemptID, name string, body io.Reader, limit int64) (Artifact, error) {
	a := Artifact{RunID: runID, AttemptID: attemptID, Name: name}
	if limit != ArtifactLimit(name) && (name != "author.json" || limit != MaxModuleAuthorArtifactBytes) {
		return a, core.ErrInvalid
	}
	if !core.ValidID(runID) || !core.ValidID(attemptID) || !ValidArtifact(name) {
		return a, core.ErrInvalid
	}
	tmp, err := os.CreateTemp(s.root, ".upload-*")
	if err != nil {
		return a, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	hash := sha256.New()
	nameHash := sha1.New() // Native Playwright attachment filenames use SHA1.
	writers := []io.Writer{tmp, hash}
	if IsEvidenceArtifact(name) {
		writers = append(writers, nameHash)
	}
	a.Size, err = io.Copy(io.MultiWriter(writers...), io.LimitReader(body, limit+1))
	if err != nil {
		return a, err
	}
	if a.Size > limit {
		return a, fmt.Errorf("%w: artifact exceeds %d MiB", core.ErrInvalid, limit>>20)
	}
	if IsScreenshotArtifact(name) {
		if _, err := png.DecodeConfig(io.NewSectionReader(tmp, 0, a.Size)); err != nil {
			return a, fmt.Errorf("%w: screenshot must be a valid PNG", core.ErrInvalid)
		}
	}
	if IsEvidenceArtifact(name) {
		if a.Size == 0 || name != fmt.Sprintf("data/%x%s", nameHash.Sum(nil), filepath.Ext(name)) {
			return a, fmt.Errorf("%w: evidence filename/content hash mismatch or empty file", core.ErrInvalid)
		}
		if strings.HasSuffix(name, ".zip") {
			var signature [4]byte
			_, err := tmp.ReadAt(signature[:], 0)
			// Basic ZIP local-file / empty-archive signatures only. Never unpack.
			if err != nil || (!bytes.Equal(signature[:], []byte{'P', 'K', 3, 4}) && !bytes.Equal(signature[:], []byte{'P', 'K', 5, 6})) {
				return a, fmt.Errorf("%w: evidence must have a ZIP signature", core.ErrInvalid)
			}
		} else {
			data, err := io.ReadAll(io.NewSectionReader(tmp, 0, a.Size))
			if err != nil {
				return a, err
			}
			if !utf8.Valid(data) {
				return a, fmt.Errorf("%w: Markdown must be UTF-8", core.ErrInvalid)
			}
		}
	}
	if err := tmp.Sync(); err != nil {
		return a, err
	}
	if err := tmp.Close(); err != nil {
		return a, err
	}
	a.SHA256 = hex.EncodeToString(hash.Sum(nil))
	// Content addressed keys prevent a conflicting retry from overwriting a saved report.
	a.StorageKey = filepath.Join(runID, attemptID, a.SHA256, name)
	path, err := s.resolve(a.StorageKey, true)
	if err != nil {
		return a, err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return a, err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return a, err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return a, err
	}
	return a, nil
}

func (s *LocalArtifacts) Open(key string) (*os.File, error) {
	path, err := s.resolve(key, false)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, core.ErrInvalid
	}
	return os.Open(path)
}

func (s *LocalArtifacts) resolve(key string, create bool) (string, error) {
	parts := strings.Split(filepath.ToSlash(key), "/")
	if (len(parts) != 4 && len(parts) != 5) || !core.ValidID(parts[0]) || !core.ValidID(parts[1]) || len(parts[2]) != 64 || !ValidArtifact(strings.Join(parts[3:], "/")) {
		return "", core.ErrInvalid
	}
	if _, err := hex.DecodeString(parts[2]); err != nil {
		return "", core.ErrInvalid
	}
	path := s.root
	for _, part := range parts[:len(parts)-1] {
		path = filepath.Join(path, part)
		if create {
			if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
				return "", err
			}
		}
		info, err := os.Lstat(path)
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", core.ErrInvalid
		}
	}
	return filepath.Join(path, parts[len(parts)-1]), nil
}

// The stored Run, never artifact contents or HTTP headers, selects the exception.
const MaxAuthorArtifactBytes = author.MaxAuthorArtifactBytes

const MaxModuleAuthorArtifactBytes = author.MaxModuleAuthorArtifactBytes

func RunArtifactLimit(name, kind, primary string) int64 {
	if name == "author.json" && kind == "author" && primary == "module-authoring" {
		return MaxModuleAuthorArtifactBytes
	}
	return ArtifactLimit(name)
}

func SaveUpload(storage ArtifactStorage, id, attemptID, name string, body io.Reader, limit int64) (Artifact, error) {
	var item Artifact
	var err error
	var index *customReportIndexMetadata
	if name == CustomReportIndex {
		var raw []byte
		raw, err = io.ReadAll(body)
		if err == nil {
			index, err = decodeCustomReportIndex(raw, id, attemptID)
			body = bytes.NewReader(raw)
		}
	}
	if err == nil {
		if limited, ok := storage.(interface {
			saveWithLimit(string, string, string, io.Reader, int64) (Artifact, error)
		}); ok {
			item, err = limited.saveWithLimit(id, attemptID, name, body, limit)
		} else {
			item, err = storage.Save(id, attemptID, name, body)
		}
	}
	item.customReportIndex = index
	return item, err
}
