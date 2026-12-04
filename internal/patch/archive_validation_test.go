package patch

import (
	"path/filepath"
	"testing"
)

func TestValidatePatchManifest(t *testing.T) {
	validHash := CalculateSHA256([]byte("hello"))

	tests := []struct {
		name    string
		files   []PatchFile
		wantErr bool
	}{
		{
			name: "valid modification",
			files: []PatchFile{
				{
					Path:   "app/User.php",
					Status: "M",
					SHA256: validHash,
				},
			},
		},
		{
			name: "missing hash",
			files: []PatchFile{
				{
					Path:   "app/User.php",
					Status: "M",
				},
			},
			wantErr: true,
		},
		{
			name: "deleted file with hash",
			files: []PatchFile{
				{
					Path:   "app/Old.php",
					Status: "D",
					SHA256: validHash,
				},
			},
			wantErr: true,
		},
		{
			name: "unsafe path",
			files: []PatchFile{
				{
					Path:   "../secret.txt",
					Status: "A",
					SHA256: validHash,
				},
			},
			wantErr: true,
		},
		{
			name: "reserved version file",
			files: []PatchFile{
				{
					Path:   "version.txt",
					Status: "M",
					SHA256: validHash,
				},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manifest := PatchManifest{
				FromVersion: "v1.0.0",
				ToVersion:   "v1.1.0",
				Files:       tt.files,
			}

			err := ValidatePatchManifest(manifest)

			if (err != nil) != tt.wantErr {
				t.Fatalf(
					"error = %v, wantErr = %v",
					err,
					tt.wantErr,
				)
			}
		})
	}
}

func TestInvalidArchiveDoesNotCreateOutput(t *testing.T) {
	outputPath := filepath.Join(t.TempDir(), "patch.tar.gz")

	manifest := PatchManifest{
		FromVersion: "v1.0.0",
		ToVersion:   "v1.1.0",
		Files: []PatchFile{
			{
				Path:   "../unsafe.txt",
				Status: "A",
			},
		},
	}

	err := CreatePatchArchive(manifest, "", outputPath)
	if err == nil {
		t.Fatal("expected archive creation to fail")
	}
}

func TestReservedVersionFileCaseVariants(t *testing.T) {
	for _, path := range []string{"VERSION.TXT", "Version.txt"} {
		manifest := PatchManifest{
			FromVersion: "v1.0.0",
			ToVersion:   "v1.1.0",
			Files:       []PatchFile{{Path: path, Status: "D"}},
		}
		if err := ValidatePatchManifest(manifest); err == nil {
			t.Fatalf("reserved version file accepted: %s", path)
		}
	}
}
