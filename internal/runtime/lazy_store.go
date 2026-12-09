package runtime

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

const lazyArchiveMagic = "GPLZ"

// LazyModEntry stores byte offset and length of one pre-transpiled pure-JS PHP module inside lazy_mods.bin.
type LazyModEntry [2]int64 // [offset, length]

// LazyModuleStore provides zero-trust, SHA-256 verified, O(1) ReadAt access to pre-transpiled
// cold PHP modules without retaining unused module source in Go or SliceVM RAM.
type LazyModuleStore struct {
	file  *os.File
	index map[string]LazyModEntry
}

// WriteLazyModuleArchive writes a single self-contained indexed lazy_mods.bin file and returns its byte size and SHA-256 hex digest.
func WriteLazyModuleArchive(path string, mods map[string]string) (int64, string, error) {
	f, err := os.Create(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()

	h := sha256.New()
	w := io.MultiWriter(f, h)

	idx := make(map[string]LazyModEntry, len(mods))
	var offset int64
	for k, code := range mods {
		b := []byte(code)
		n, err := w.Write(b)
		if err != nil {
			return 0, "", err
		}
		idx[k] = LazyModEntry{offset, int64(n)}
		offset += int64(n)
	}

	idxOffset := offset
	rawIdx, err := json.Marshal(idx)
	if err != nil {
		return 0, "", err
	}
	nIdx, err := w.Write(rawIdx)
	if err != nil {
		return 0, "", err
	}
	offset += int64(nIdx)

	var trailer [12]byte
	binary.LittleEndian.PutUint64(trailer[0:8], uint64(idxOffset))
	copy(trailer[8:12], lazyArchiveMagic)
	if _, err := w.Write(trailer[:]); err != nil {
		return 0, "", err
	}
	offset += int64(len(trailer))

	return offset, hex.EncodeToString(h.Sum(nil)), nil
}

// OpenLazyModuleStore opens lazy_mods.bin, verifies its SHA-256 digest if expectedSHA != "",
// and loads only the compact offset index into memory.
func OpenLazyModuleStore(path, expectedSHA string) (*LazyModuleStore, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	size := st.Size()
	if size < 12 {
		_ = f.Close()
		return nil, fmt.Errorf("lazy store %s: file too small (%d bytes)", path, size)
	}

	if expectedSHA != "" {
		h := sha256.New()
		if _, err := io.Copy(h, f); err != nil {
			_ = f.Close()
			return nil, err
		}
		got := hex.EncodeToString(h.Sum(nil))
		if got != expectedSHA {
			_ = f.Close()
			return nil, fmt.Errorf("lazy store %s: sha256 mismatch (got %s, want %s)", path, got, expectedSHA)
		}
	}

	var trailer [12]byte
	if _, err := f.ReadAt(trailer[:], size-12); err != nil {
		_ = f.Close()
		return nil, err
	}
	if string(trailer[8:12]) != lazyArchiveMagic {
		_ = f.Close()
		return nil, fmt.Errorf("lazy store %s: invalid archive magic", path)
	}
	idxOffset := int64(binary.LittleEndian.Uint64(trailer[0:8]))
	if idxOffset < 0 || idxOffset > size-12 {
		_ = f.Close()
		return nil, fmt.Errorf("lazy store %s: corrupt index offset %d", path, idxOffset)
	}

	idxLen := (size - 12) - idxOffset
	idxBytes := make([]byte, idxLen)
	if _, err := f.ReadAt(idxBytes, idxOffset); err != nil {
		_ = f.Close()
		return nil, err
	}
	var idx map[string]LazyModEntry
	if err := json.Unmarshal(idxBytes, &idx); err != nil {
		_ = f.Close()
		return nil, err
	}

	return &LazyModuleStore{file: f, index: idx}, nil
}

// Get reads one pre-transpiled pure-JS module body by exact VFS path via thread-safe ReadAt.
func (s *LazyModuleStore) Get(vfsPath string) (string, bool) {
	if s == nil || s.file == nil {
		return "", false
	}
	ent, ok := s.index[vfsPath]
	if !ok || ent[1] < 0 {
		return "", false
	}
	buf := make([]byte, ent[1])
	if _, err := s.file.ReadAt(buf, ent[0]); err != nil {
		return "", false
	}
	return string(buf), true
}

// Close releases the underlying read-only file descriptor.
func (s *LazyModuleStore) Close() error {
	if s == nil || s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}
