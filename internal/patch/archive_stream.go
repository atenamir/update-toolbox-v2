package patch

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
)

const (
	maxCompressedArchiveBytes int64 = 64 << 30
	// Budget TAR headers, padding, extended metadata and payload together.
	maxTarOverheadBytes int64 = 256 << 20
)

type archiveStream struct {
	file       *os.File
	initial    os.FileInfo
	ctx        context.Context
	compressed *bufio.Reader
	gzip       *gzip.Reader
	decoded    *io.LimitedReader
	tar        *tar.Reader
}

// openBoundedArchive only accepts regular bounded inputs and a single gzip
// member. The uncompressed limit includes metadata and TAR headers, not only
// the payload sizes declared in those headers.
func openBoundedArchive(path string, limit int64) (*archiveStream, error) {
	return openBoundedArchiveContext(context.Background(), path, limit)
}

func openBoundedArchiveContext(ctx context.Context, path string, limit int64) (*archiveStream, error) {
	if ctx == nil || limit <= 0 {
		return nil, errors.New("context and positive archive limit required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > maxCompressedArchiveBytes {
		return nil, errors.New("invalid or oversized compressed archive")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() || opened.Size() != info.Size() {
		_ = file.Close()
		return nil, errors.New("archive changed during open")
	}
	compressed := bufio.NewReader(&io.LimitedReader{R: contextBundleReader{ctx: ctx, reader: file}, N: opened.Size()})
	gz, err := gzip.NewReader(compressed)
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("open gzip: %w", err)
	}
	gz.Multistream(false)
	decoded := &io.LimitedReader{R: contextBundleReader{ctx: ctx, reader: gz}, N: limit}
	return &archiveStream{file: file, initial: opened, ctx: ctx, compressed: compressed, gzip: gz, decoded: decoded, tar: tar.NewReader(decoded)}, nil
}

func (s *archiveStream) Close() {
	_ = s.gzip.Close()
	_ = s.file.Close()
}

// finish verifies the gzip checksum by reaching its actual EOF. Do not drain
// arbitrary data following the TAR end marker: even a single extra byte is
// invalid for our canonical release archive format.
func (s *archiveStream) finish() error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if s.decoded.N <= 0 {
		return errors.New("decompressed archive size limit exceeded")
	}
	var extra [1]byte
	n, err := s.decoded.Read(extra[:])
	if n != 0 {
		return errors.New("unexpected data after TAR end")
	}
	if err != io.EOF {
		return fmt.Errorf("invalid gzip trailer: %w", err)
	}
	if _, err := s.compressed.Peek(1); err != io.EOF {
		if err == nil {
			return errors.New("unexpected compressed trailing data or concatenated gzip member")
		}
		return err
	}
	after, err := s.file.Stat()
	if err != nil {
		return err
	}
	if after.Size() != s.initial.Size() || !after.ModTime().Equal(s.initial.ModTime()) {
		return errors.New("archive changed during verification")
	}
	return s.ctx.Err()
}
