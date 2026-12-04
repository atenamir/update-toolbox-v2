package version

import (
	"errors"
	"testing"
)

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		name   string
		left   string
		right  string
		scheme Scheme
		want   int
	}{
		{name: "numeric segments", left: "v1.10.0", right: "v1.9.0", want: 1},
		{name: "prerelease", left: "1.0.0-rc.1", right: "1.0.0", want: -1},
		{name: "hyphenated prerelease", left: "1.0.0-alpha-beta", right: "1.0.0-beta", want: -1},
		{name: "build metadata", left: "1.0.0+one", right: "v1.0.0+two", want: 0},
		{name: "non semver numeric", left: "2026.11.29.2", right: "2026.11.29.10", scheme: SchemeNumeric, want: -1},
		{name: "trailing numeric zero", left: "2.5", right: "2.5.0", scheme: SchemeNumeric, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			left, err := Parse(tt.left, tt.scheme)
			if err != nil {
				t.Fatal(err)
			}
			right, err := Parse(tt.right, tt.scheme)
			if err != nil {
				t.Fatal(err)
			}
			got, err := Compare(left, right)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("Compare() = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestOpaqueVersionsNeverClaimSafeUpgrade(t *testing.T) {
	for _, policy := range []TransitionPolicy{
		{},
		{Scheme: SchemeOpaque, AllowUnordered: true},
	} {
		_, err := ValidateTransition("release-a", "release-a", "release-b", policy)
		if !errors.Is(err, ErrUnorderedVersion) {
			t.Fatalf("policy %#v: error = %v, want ErrUnorderedVersion", policy, err)
		}
	}
}

func TestCompareRejectsMixedSchemes(t *testing.T) {
	semver, err := Parse("1.0.0", SchemeAuto)
	if err != nil {
		t.Fatal(err)
	}
	numeric, err := Parse("1.0", SchemeAuto)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compare(semver, numeric); !errors.Is(err, ErrUnorderedVersion) {
		t.Fatalf("error = %v, want ErrUnorderedVersion", err)
	}
}

func TestV1StyleVersions(t *testing.T) {
	// V1's package.json uses a platform version without v and component tags
	// with v. Both must be accepted without rewriting their source strings.
	plain, err := Parse("20.1.23", SchemeAuto)
	if err != nil {
		t.Fatal(err)
	}
	tag, err := Parse("v20.1.23", SchemeAuto)
	if err != nil {
		t.Fatal(err)
	}
	if !Equivalent(plain, tag) || tag.String() != "v20.1.23" {
		t.Fatalf("expected equivalent versions preserving raw tag: %#v %#v", plain, tag)
	}
}

func TestValidateTransitionPolicy(t *testing.T) {
	tests := []struct {
		name       string
		installed  string
		source     string
		target     string
		policy     TransitionPolicy
		wantError  error
		wantChange Change
	}{
		{name: "upgrade", installed: "v1.9.0", source: "1.9.0", target: "1.10.0", wantChange: ChangeUpgrade},
		{name: "already applied patch", installed: "v1.10.0", source: "1.9.0", target: "1.10.0", wantError: ErrSameVersion},
		{name: "old patch against newer installation", installed: "2.0.0", source: "1.9.0", target: "1.10.0", wantError: ErrDowngrade},
		{name: "installed mismatch", installed: "1.8.0", source: "1.9.0", target: "1.10.0", wantError: ErrInstalledMismatch},
		{name: "downgrade rejected", installed: "2.0.0", source: "2.0.0", target: "1.9.0", wantError: ErrDowngrade},
		{name: "downgrade remains forbidden even with legacy override", installed: "2.0.0", source: "2.0.0", target: "1.9.0", policy: TransitionPolicy{AllowDowngrade: true}, wantError: ErrDowngrade},
		{name: "same rejected", installed: "1.0.0", source: "1.0.0", target: "v1.0.0", wantError: ErrSameVersion},
		{name: "same explicit", installed: "1.0.0", source: "1.0.0", target: "v1.0.0", policy: TransitionPolicy{AllowSame: true}, wantChange: ChangeSame},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transition, err := ValidateTransition(tt.installed, tt.source, tt.target, tt.policy)
			if tt.wantError != nil {
				if !errors.Is(err, tt.wantError) {
					t.Fatalf("error = %v, want %v", err, tt.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if transition.Change != tt.wantChange {
				t.Fatalf("change = %q, want %q", transition.Change, tt.wantChange)
			}
		})
	}
}

func TestParseRejectsInvalidVersions(t *testing.T) {
	for _, value := range []string{"", "1.0.0 2", "1.0.0-01"} {
		if _, err := Parse(value, SchemeSemVer); !errors.Is(err, ErrInvalidVersion) {
			t.Fatalf("Parse(%q) error = %v", value, err)
		}
	}
}

func TestAutoSchemeRejectsUnsafeVersionTokens(t *testing.T) {
	for _, value := range []string{
		`{"version":"20.1.23"}`,
		"1.0.0 2",
		"v1.0.0;rm",
		"x\nother",
	} {
		if _, err := Parse(value, SchemeAuto); !errors.Is(err, ErrInvalidVersion) {
			t.Errorf("Parse(%q) error = %v, want ErrInvalidVersion", value, err)
		}
	}
}
