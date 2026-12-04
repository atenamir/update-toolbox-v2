package version

import (
	"errors"
	"fmt"
	"strings"
)

// Scheme defines the parsing and ordering rules for a version identifier.
// An empty Scheme is treated as SchemeAuto for backwards compatibility.
type Scheme string

const (
	SchemeAuto    Scheme = "auto"
	SchemeSemVer  Scheme = "semver"
	SchemeNumeric Scheme = "numeric"
	SchemeOpaque  Scheme = "opaque"
)

var (
	ErrInvalidVersion    = errors.New("invalid version")
	ErrUnorderedVersion  = errors.New("versions cannot be ordered")
	ErrInstalledMismatch = errors.New("installed version does not match package source")
	ErrDowngrade         = errors.New("version downgrade is not allowed")
	ErrSameVersion       = errors.New("same-version installation is not allowed")
)

// Value is a parsed version. Opaque versions support equality checks but do not
// have an implicit ordering.
type Value struct {
	raw        string
	scheme     Scheme
	core       []string
	prerelease []identifier
}

type identifier struct {
	text    string
	numeric bool
	number  string
}

func (v Value) String() string { return v.raw }
func (v Value) Scheme() Scheme { return v.scheme }

// Parse parses a version using an explicit scheme. Auto recognizes SemVer and
// dotted numeric versions; other safe tokens are retained as opaque versions.
func Parse(input string, scheme Scheme) (Value, error) {
	raw := strings.TrimSpace(input)
	if err := validateToken(raw); err != nil {
		return Value{}, err
	}

	switch scheme {
	case "", SchemeAuto:
		if value, err := parseSemVer(raw); err == nil {
			return value, nil
		}
		if value, err := parseNumeric(raw); err == nil {
			return value, nil
		}
		return Value{raw: raw, scheme: SchemeOpaque}, nil
	case SchemeSemVer:
		return parseSemVer(raw)
	case SchemeNumeric:
		return parseNumeric(raw)
	case SchemeOpaque:
		return Value{raw: raw, scheme: SchemeOpaque}, nil
	default:
		return Value{}, fmt.Errorf("%w: unsupported scheme %q", ErrInvalidVersion, scheme)
	}
}

// validateToken accepts conservative, common release identifiers and Git tags.
// This also prevents arbitrary JSON, control syntax or shell metacharacters
// from being silently treated as an opaque version by SchemeAuto.
func validateToken(raw string) error {
	if raw == "" {
		return fmt.Errorf("%w: value is empty", ErrInvalidVersion)
	}
	if len(raw) > 256 {
		return fmt.Errorf("%w: value exceeds 256 bytes", ErrInvalidVersion)
	}
	for _, r := range raw {
		valid := (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '.' || r == '-' || r == '_' || r == '/' || r == '+'
		if !valid {
			return fmt.Errorf("%w: unsupported character %q in version", ErrInvalidVersion, r)
		}
	}
	return nil
}

func parseSemVer(raw string) (Value, error) {
	value := strings.TrimPrefix(strings.TrimPrefix(raw, "v"), "V")
	mainAndBuild := strings.Split(value, "+")
	if len(mainAndBuild) > 2 || (len(mainAndBuild) == 2 && !validIdentifiers(mainAndBuild[1], false)) {
		return Value{}, fmt.Errorf("%w: %q is not valid SemVer", ErrInvalidVersion, raw)
	}

	mainAndPre := strings.SplitN(mainAndBuild[0], "-", 2)

	coreParts := strings.Split(mainAndPre[0], ".")
	if len(coreParts) != 3 {
		return Value{}, fmt.Errorf("%w: %q is not valid SemVer", ErrInvalidVersion, raw)
	}
	core, err := parseNumbers(coreParts, true)
	if err != nil {
		return Value{}, fmt.Errorf("%w: %q is not valid SemVer", ErrInvalidVersion, raw)
	}

	var prerelease []identifier
	if len(mainAndPre) == 2 {
		if !validIdentifiers(mainAndPre[1], true) {
			return Value{}, fmt.Errorf("%w: %q is not valid SemVer", ErrInvalidVersion, raw)
		}
		for _, part := range strings.Split(mainAndPre[1], ".") {
			id := identifier{text: part}
			if isDigits(part) {
				id.numeric = true
				id.number = normalizeNumber(part)
			}
			prerelease = append(prerelease, id)
		}
	}

	return Value{raw: raw, scheme: SchemeSemVer, core: core, prerelease: prerelease}, nil
}

func parseNumeric(raw string) (Value, error) {
	value := strings.TrimPrefix(strings.TrimPrefix(raw, "v"), "V")
	parts := strings.Split(value, ".")
	core, err := parseNumbers(parts, false)
	if err != nil {
		return Value{}, fmt.Errorf("%w: %q is not a dotted numeric version", ErrInvalidVersion, raw)
	}
	return Value{raw: raw, scheme: SchemeNumeric, core: core}, nil
}

func parseNumbers(parts []string, rejectLeadingZero bool) ([]string, error) {
	if len(parts) == 0 {
		return nil, ErrInvalidVersion
	}
	numbers := make([]string, 0, len(parts))
	for _, part := range parts {
		if !isDigits(part) || (rejectLeadingZero && len(part) > 1 && part[0] == '0') {
			return nil, ErrInvalidVersion
		}
		numbers = append(numbers, normalizeNumber(part))
	}
	return numbers, nil
}

func validIdentifiers(value string, rejectNumericLeadingZero bool) bool {
	if value == "" {
		return false
	}
	for _, part := range strings.Split(value, ".") {
		if part == "" || (rejectNumericLeadingZero && isDigits(part) && len(part) > 1 && part[0] == '0') {
			return false
		}
		for _, r := range part {
			if !((r >= '0' && r <= '9') || (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '-') {
				return false
			}
		}
	}
	return true
}

func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Compare compares ordered versions. It returns -1, 0, or 1. Two unequal
// opaque versions deliberately return ErrUnorderedVersion.
func Compare(left, right Value) (int, error) {
	if left.scheme == SchemeOpaque || right.scheme == SchemeOpaque {
		if left.scheme == right.scheme && left.raw == right.raw {
			return 0, nil
		}
		return 0, fmt.Errorf("%w: %q and %q", ErrUnorderedVersion, left.raw, right.raw)
	}

	// Never silently compare versions interpreted under different rules.
	// In particular, a Numeric version is not interchangeable with SemVer.
	if left.scheme != right.scheme {
		return 0, fmt.Errorf("%w: incompatible schemes %q and %q", ErrUnorderedVersion, left.scheme, right.scheme)
	}

	comparison := compareCore(left.core, right.core)
	if comparison != 0 {
		return comparison, nil
	}

	if left.scheme == SchemeSemVer {
		return comparePrerelease(left.prerelease, right.prerelease), nil
	}
	return 0, nil
}

func compareCore(left, right []string) int {
	length := len(left)
	if len(right) > length {
		length = len(right)
	}
	for i := 0; i < length; i++ {
		l, r := "0", "0"
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		if result := compareNumber(l, r); result != 0 {
			return result
		}
	}
	return 0
}

func normalizeNumber(value string) string {
	normalized := strings.TrimLeft(value, "0")
	if normalized == "" {
		return "0"
	}
	return normalized
}

func compareNumber(left, right string) int {
	if len(left) < len(right) {
		return -1
	}
	if len(left) > len(right) {
		return 1
	}
	return strings.Compare(left, right)
}

func comparePrerelease(left, right []identifier) int {
	if len(left) == 0 && len(right) == 0 {
		return 0
	}
	if len(left) == 0 {
		return 1
	}
	if len(right) == 0 {
		return -1
	}
	length := len(left)
	if len(right) < length {
		length = len(right)
	}
	for i := 0; i < length; i++ {
		l, r := left[i], right[i]
		if l.numeric && r.numeric {
			if result := compareNumber(l.number, r.number); result != 0 {
				return result
			}
			continue
		}
		if l.numeric != r.numeric {
			if l.numeric {
				return -1
			}
			return 1
		}
		if result := strings.Compare(l.text, r.text); result != 0 {
			return result
		}
	}
	if len(left) < len(right) {
		return -1
	}
	if len(left) > len(right) {
		return 1
	}
	return 0
}

// Equivalent reports whether two versions identify the same release.
func Equivalent(left, right Value) bool {
	comparison, err := Compare(left, right)
	return err == nil && comparison == 0
}

type Change string

const (
	ChangeUpgrade   Change = "upgrade"
	ChangeSame      Change = "same"
	ChangeDowngrade Change = "downgrade"
	ChangeUnordered Change = "unordered"
)

// TransitionPolicy defines exceptional transitions. Its zero value is the
// secure default: ordered upgrades only.
type TransitionPolicy struct {
	Scheme Scheme
	// Deprecated: never honored. Downgrades are forbidden in V2.
	AllowDowngrade bool
	AllowSame      bool
	// Deprecated: kept so existing callers still compile. An unordered
	// transition is never safe to apply without independent proof of order.
	AllowUnordered bool
}

type Transition struct {
	Installed Value
	Source    Value
	Target    Value
	Change    Change
}

// ValidateTransition proves that the package starts at the installed version
// and that the requested transition is allowed by policy.
func ValidateTransition(installed, source, target string, policy TransitionPolicy) (Transition, error) {
	scheme := policy.Scheme
	if scheme == "" {
		scheme = SchemeAuto
	}
	installedValue, err := Parse(installed, scheme)
	if err != nil {
		return Transition{}, fmt.Errorf("installed version: %w", err)
	}
	sourceValue, err := Parse(source, scheme)
	if err != nil {
		return Transition{}, fmt.Errorf("package source version: %w", err)
	}
	targetValue, err := Parse(target, scheme)
	if err != nil {
		return Transition{}, fmt.Errorf("package target version: %w", err)
	}

	transition := Transition{Installed: installedValue, Source: sourceValue, Target: targetValue}
	if !Equivalent(installedValue, sourceValue) {
		// A previously applied patch must report its actual destination,
		// rather than misleading the operator with a source mismatch.
		if Equivalent(installedValue, targetValue) {
			transition.Change = ChangeSame
			return transition, fmt.Errorf("%w: already using version %q (%w)", ErrSameVersion, installed, ErrInstalledMismatch)
		}
		if cmp, err := Compare(installedValue, targetValue); err == nil && cmp > 0 {
			transition.Change = ChangeDowngrade
			return transition, fmt.Errorf("%w: installed %q, requested %q (%w)", ErrDowngrade, installed, target, ErrInstalledMismatch)
		}
		return transition, fmt.Errorf("%w: package requires %q, installed version is %q", ErrInstalledMismatch, source, installed)
	}

	comparison, err := Compare(sourceValue, targetValue)
	if err != nil {
		// An opaque Git tag may identify a release but cannot establish
		// whether that release is newer. Do not treat "different" as "upgrade".
		return transition, fmt.Errorf("compare package versions: %w", err)
	}

	switch {
	case comparison < 0:
		transition.Change = ChangeUpgrade
	case comparison == 0:
		transition.Change = ChangeSame
		if !policy.AllowSame {
			return transition, fmt.Errorf("%w: %q", ErrSameVersion, target)
		}
	case comparison > 0:
		transition.Change = ChangeDowngrade
		return transition, fmt.Errorf("%w: %q -> %q", ErrDowngrade, source, target)
	}

	return transition, nil
}
