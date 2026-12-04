package patch

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestArchiveRejectsTrailingCompressedAndDecompressedData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "patch.tar.gz")
	m := PatchManifest{FromVersion: "1.0.0", ToVersion: "1.1.0"}
	if err := CreatePatchArchive(m, "", path); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyPatchArchive(path); err != nil {
		t.Fatal(err)
	}
	for name, extra := range map[string][]byte{"trailing": []byte("extra"), "second-member": original} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(dir, name+".tar.gz")
			data := append(append([]byte(nil), original...), extra...)
			if err := os.WriteFile(p, data, 0600); err != nil {
				t.Fatal(err)
			}
			if VerifyPatchArchive(p) == nil {
				t.Fatal("extra compressed data accepted")
			}
		})
	}
	gz, err := gzip.NewReader(bytes.NewReader(original))
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	_ = gz.Close()
	var out bytes.Buffer
	writer := gzip.NewWriter(&out)
	if _, err := writer.Write(append(decoded, []byte("hidden-after-tar")...)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, out.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if VerifyPatchArchive(path) == nil {
		t.Fatal("extra decompressed data accepted")
	}
}

func TestBoundedArchiveRejectsLimitBeforeTrailer(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bounded.tar.gz")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if err := writeTarEntry(tw, "files/test", make([]byte, 4096)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	stream, err := openBoundedArchive(p, 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if _, err := stream.tar.Next(); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, stream.tar); err == nil {
		t.Fatal("decompression exceeded byte budget without error")
	}
}
