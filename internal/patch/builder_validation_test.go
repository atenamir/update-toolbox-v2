package patch

import "testing"

func TestValidateChangedFiles(t *testing.T) {
	tests := []struct {
		name    string
		files   []ChangedFile
		wantErr bool
	}{
		{
			name: "valid files",
			files: []ChangedFile{
				{Path: "app/User.php", Status: "M"},
				{Path: "app/New.php", Status: "A"},
				{Path: "app/Old.php", Status: "D"},
			},
		},
		{
			name: "duplicate path",
			files: []ChangedFile{
				{Path: "app/User.php", Status: "M"},
				{Path: "app/User.php", Status: "D"},
			},
			wantErr: true,
		},
		{
			name: "path traversal",
			files: []ChangedFile{
				{Path: "../secret.txt", Status: "A"},
			},
			wantErr: true,
		},
		{
			name: "unsupported status",
			files: []ChangedFile{
				{Path: "app/User.php", Status: "T"},
			},
			wantErr: true,
		},
		{
			name: "reserved manifest path",
			files: []ChangedFile{
				{Path: "manifest.json", Status: "M"},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateChangedFiles(tt.files)

			if (err != nil) != tt.wantErr {
				t.Fatalf(
					"ValidateChangedFiles() error = %v, wantErr = %v",
					err,
					tt.wantErr,
				)
			}
		})
	}
}
