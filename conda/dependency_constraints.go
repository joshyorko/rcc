package conda

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var diagnosticRelease = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)*$`)
var diagnosticConstraint = regexp.MustCompile(`^(===|==|!=|>=|<=|~=|>|<|=)?(.+)$`)

type diagnosticBound struct {
	version   []uint64
	inclusive bool
}

type diagnosticInterval struct {
	lower, upper     *diagnosticBound
	excludes         [][]uint64
	excludedPrefixes []diagnosticInterval
}

func releaseNumbers(version string) ([]uint64, bool) {
	if !diagnosticRelease.MatchString(version) {
		return nil, false
	}
	parts := strings.Split(version, ".")
	result := make([]uint64, len(parts))
	for i, part := range parts {
		value, err := strconv.ParseUint(part, 10, 64)
		if err != nil {
			return nil, false
		}
		result[i] = value
	}
	return result, true
}

func compareReleases(left, right []uint64) int {
	size := len(left)
	if len(right) > size {
		size = len(right)
	}
	for i := 0; i < size; i++ {
		var a, b uint64
		if i < len(left) {
			a = left[i]
		}
		if i < len(right) {
			b = right[i]
		}
		if a < b {
			return -1
		}
		if a > b {
			return 1
		}
	}
	return 0
}

func (it *diagnosticInterval) addLower(version []uint64, inclusive bool) {
	if it.lower == nil || compareReleases(version, it.lower.version) > 0 || compareReleases(version, it.lower.version) == 0 && !inclusive {
		it.lower = &diagnosticBound{version, inclusive}
	}
}
func (it *diagnosticInterval) addUpper(version []uint64, inclusive bool) {
	if it.upper == nil || compareReleases(version, it.upper.version) < 0 || compareReleases(version, it.upper.version) == 0 && !inclusive {
		it.upper = &diagnosticBound{version, inclusive}
	}
}

func (it *diagnosticInterval) empty() bool {
	if it.lower == nil || it.upper == nil {
		return false
	}
	cmp := compareReleases(it.lower.version, it.upper.version)
	if cmp > 0 || cmp == 0 && (!it.lower.inclusive || !it.upper.inclusive) {
		return true
	}
	if cmp == 0 {
		for _, excluded := range it.excludes {
			if compareReleases(excluded, it.lower.version) == 0 {
				return true
			}
		}
	}
	if len(it.excludedPrefixes) > 0 {
		sorted := append([]diagnosticInterval(nil), it.excludedPrefixes...)
		sort.Slice(sorted, func(i, j int) bool {
			return compareReleases(sorted[i].lower.version, sorted[j].lower.version) < 0
		})
		covered := it.lower.version
		coveredOpen := !it.lower.inclusive
		for _, excluded := range sorted {
			cmpLower := compareReleases(excluded.lower.version, covered)
			if cmpLower > 0 {
				break
			}
			if compareReleases(excluded.upper.version, covered) > 0 {
				covered = excluded.upper.version
				coveredOpen = false
			}
		}
		cmpUpper := compareReleases(covered, it.upper.version)
		if cmpUpper > 0 || cmpUpper == 0 && (!it.upper.inclusive || coveredOpen) {
			return true
		}
	}
	return false
}

func (it *diagnosticInterval) contains(version []uint64) bool {
	if it.lower != nil {
		cmp := compareReleases(version, it.lower.version)
		if cmp < 0 || cmp == 0 && !it.lower.inclusive {
			return false
		}
	}
	if it.upper != nil {
		cmp := compareReleases(version, it.upper.version)
		if cmp > 0 || cmp == 0 && !it.upper.inclusive {
			return false
		}
	}
	for _, excluded := range it.excludes {
		if compareReleases(version, excluded) == 0 {
			return false
		}
	}
	for _, excluded := range it.excludedPrefixes {
		if excluded.contains(version) {
			return false
		}
	}
	return true
}

func addDiagnosticConstraints(interval *diagnosticInterval, constraint string, pypi bool) bool {
	if constraint == "" {
		return true
	}
	for _, clause := range strings.Split(constraint, ",") {
		parts := diagnosticConstraint.FindStringSubmatch(strings.TrimSpace(clause))
		if len(parts) != 3 {
			return false
		}
		operator, text := parts[1], strings.TrimSpace(parts[2])
		hasWildcard := strings.HasSuffix(text, ".*")
		if hasWildcard && operator == "~=" {
			return false
		}
		prefix := hasWildcard || (!pypi && (operator == "=" || operator == ""))
		if hasWildcard {
			text = strings.TrimSuffix(text, ".*")
		}
		version, ok := releaseNumbers(text)
		if !ok {
			return false
		}
		if operator == "~=" || prefix && (operator == "=" || operator == "==" || operator == "" || operator == "!=") {
			upper := append([]uint64(nil), version...)
			if operator == "~=" {
				if len(upper) < 2 {
					return false
				}
				upper = upper[:len(upper)-1]
			}
			if upper[len(upper)-1] == ^uint64(0) {
				return false
			}
			upper[len(upper)-1]++
			if operator == "!=" {
				interval.excludedPrefixes = append(interval.excludedPrefixes, diagnosticInterval{lower: &diagnosticBound{version, true}, upper: &diagnosticBound{upper, false}})
			} else {
				interval.addLower(version, true)
				interval.addUpper(upper, false)
			}
			continue
		}
		if prefix {
			return false
		}
		switch operator {
		case "", "=", "==":
			interval.addLower(version, true)
			interval.addUpper(version, true)
		case "===":
			// Arbitrary string equality cannot be reduced to numeric range equality.
			return false
		case "!=":
			interval.excludes = append(interval.excludes, version)
		case ">=":
			interval.addLower(version, true)
		case ">":
			interval.addLower(version, false)
		case "<=":
			interval.addUpper(version, true)
		case "<":
			interval.addUpper(version, false)
		default:
			return false
		}
	}
	return true
}

func diagnosticSatisfaction(constraint, version string, pypi bool) (bool, bool) {
	if constraint == "" {
		return true, true
	}
	clauses := strings.Split(constraint, ",")
	if len(clauses) == 1 {
		c := strings.TrimSpace(clauses[0])
		if strings.HasPrefix(c, "===") {
			return strings.TrimPrefix(c, "===") == version, true
		}
		if c == "=="+version || c == "="+version {
			return true, true
		}
		if c == "!="+version {
			return false, true
		}
	}
	var numericClauses []string
	for _, rawClause := range clauses {
		c := strings.TrimSpace(rawClause)
		if strings.HasPrefix(c, "===") {
			if strings.TrimPrefix(c, "===") != version {
				return false, true
			}
			continue
		}
		numericClauses = append(numericClauses, c)
	}
	if len(numericClauses) == 0 {
		return true, true
	}
	var interval diagnosticInterval
	if !addDiagnosticConstraints(&interval, strings.Join(numericClauses, ","), pypi) {
		return false, false
	}
	installed, ok := releaseNumbers(version)
	if !ok {
		return false, false
	}
	return interval.contains(installed), true
}
