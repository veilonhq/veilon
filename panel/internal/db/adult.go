package db

import "strings"

// Adult content filter modes of a user or group ("" = inherit).
const (
	AdultInherit = ""
	AdultOn      = "on"
	AdultOff     = "off"
)

// NormAdult turns an API value ("inherit", "on", "off", "") into the
// stored form; ok is false for anything else.
func NormAdult(v string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "inherit":
		return AdultInherit, true
	case AdultOn:
		return AdultOn, true
	case AdultOff:
		return AdultOff, true
	}
	return "", false
}

// AdultAPI is the API form of a stored mode ("inherit" for "").
func AdultAPI(v string) string {
	if v == AdultOn || v == AdultOff {
		return v
	}
	return "inherit"
}

// AdultEffective reports whether the adult content filter applies: the
// user's own setting wins over the group's, which wins over the global one.
func AdultEffective(global bool, group, user string) bool {
	for _, m := range []string{user, group} {
		switch m {
		case AdultOn:
			return true
		case AdultOff:
			return false
		}
	}
	return global
}
