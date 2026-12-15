package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Target is where backups are kept: a server folder or an S3 bucket.
// Keys look like backups/<name>/part-00001.age.
type Target interface {
	Put(ctx context.Context, key, contentType string, data []byte) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
}

// Folder keeps backups in a folder on the server.
type Folder string

func (f Folder) path(key string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(key))
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("invalid key %q", key)
	}
	return filepath.Join(string(f), clean), nil
}

// Put writes the file through a temporary file, so a crash never leaves a
// half-written part under its final name.
func (f Folder) Put(_ context.Context, key, _ string, data []byte) error {
	p, err := f.path(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".part-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

func (f Folder) Get(_ context.Context, key string) ([]byte, error) {
	p, err := f.path(key)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(p)
}

// Delete removes the file, and the backup's folder once it is empty.
func (f Folder) Delete(_ context.Context, key string) error {
	p, err := f.path(key)
	if err != nil {
		return err
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(filepath.Dir(p)) // fails while other files are left
	return nil
}

// Open returns the encrypted stream of a backup on disk: a folder with
// its parts (as copied from the target), or one file holding the joined
// parts. With an index.json in the folder, its parts are checked against
// their checksums while they are read.
func Open(path string) (io.ReadCloser, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return os.Open(path)
	}
	var parts []Part
	if raw, err := os.ReadFile(filepath.Join(path, "index.json")); err == nil {
		var idx Index
		if err := json.Unmarshal(raw, &idx); err != nil {
			return nil, fmt.Errorf("read index.json: %w", err)
		}
		parts = idx.Parts
	} else {
		names, err := filepath.Glob(filepath.Join(path, "part-*.age"))
		if err != nil {
			return nil, err
		}
		sort.Strings(names)
		for _, n := range names {
			parts = append(parts, Part{Name: filepath.Base(n)})
		}
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("no backup parts (part-00001.age and on) in %s", path)
	}
	return &partReader{parts: parts, open: func(name string) (io.ReadCloser, error) {
		return os.Open(filepath.Join(path, name))
	}}, nil
}

// OpenTarget returns the encrypted stream of the backup called name in a
// target, reading its parts one by one.
func OpenTarget(ctx context.Context, t Target, name string) (io.ReadCloser, error) {
	if !validName(name) {
		return nil, fmt.Errorf("invalid backup name %q", name)
	}
	idx, err := ReadIndex(ctx, t, name)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", indexKey(name), err)
	}
	if len(idx.Parts) == 0 {
		return nil, fmt.Errorf("the backup %s has no parts", name)
	}
	return &partReader{parts: idx.Parts, open: func(part string) (io.ReadCloser, error) {
		data, err := t.Get(ctx, key(name, part))
		if err != nil {
			return nil, err
		}
		return io.NopCloser(bytes.NewReader(data)), nil
	}}, nil
}

func validName(name string) bool {
	return name != "" && !strings.ContainsAny(name, `/\`) && !strings.Contains(name, "..")
}

// partReader joins parts, checking each against its size and checksum
// when they are known.
type partReader struct {
	parts []Part
	open  func(name string) (io.ReadCloser, error)
	i     int
	cur   io.ReadCloser
	h     hash.Hash
	n     int64
}

func (p *partReader) Read(b []byte) (int, error) {
	for {
		if p.cur == nil {
			if p.i >= len(p.parts) {
				return 0, io.EOF
			}
			rc, err := p.open(p.parts[p.i].Name)
			if err != nil {
				return 0, fmt.Errorf("open %s: %w", p.parts[p.i].Name, err)
			}
			p.cur, p.h, p.n = rc, sha256.New(), 0
		}
		n, err := p.cur.Read(b)
		p.h.Write(b[:n])
		p.n += int64(n)
		if errors.Is(err, io.EOF) {
			part := p.parts[p.i]
			p.cur.Close()
			p.cur = nil
			p.i++
			if part.SHA256 != "" && (p.n != part.Size || hex.EncodeToString(p.h.Sum(nil)) != part.SHA256) {
				return n, fmt.Errorf("%s is damaged: its checksum does not match index.json", part.Name)
			}
			if n > 0 {
				return n, nil
			}
			continue
		}
		return n, err
	}
}

func (p *partReader) Close() error {
	if p.cur != nil {
		return p.cur.Close()
	}
	return nil
}

// ReadIndex reads a backup's index.json from a target.
func ReadIndex(ctx context.Context, t Target, name string) (Index, error) {
	var idx Index
	raw, err := t.Get(ctx, indexKey(name))
	if err != nil {
		return idx, err
	}
	return idx, json.Unmarshal(raw, &idx)
}
