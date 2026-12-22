package main

import (
	"net/url"
	"strings"
	"unicode"
)

// maxClientNameRunes bounds the name a client gives itself.
const maxClientNameRunes = 64

// blankRunes are letters and symbols by category that draw nothing.
const blankRunes = "\u115f\u1160\u2800\u3164\uffa0\U0001d159"

// printable makes s one line of characters that show: line breaks and blanks
// become single spaces; control, formatting (bidi and zero-width included),
// private and broken characters go. Marks show only on a character they
// belong to, so a text of nothing else is empty.
func printable(s string) string {
	s = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r) || strings.ContainsRune(blankRunes, r):
			return ' '
		case !unicode.IsGraphic(r) || r == unicode.ReplacementChar:
			return -1
		}
		return r
	}, s)), " ")
	if strings.IndexFunc(s, func(r rune) bool { return r != ' ' && !unicode.IsMark(r) }) < 0 {
		return ""
	}
	return s
}

// cleanClientName is the only form a client's own name is kept and shown in:
// the client chose it, and nobody checked it. "" when nothing is left.
func cleanClientName(s string) string {
	s = printable(s)
	if r := []rune(s); len(r) > maxClientNameRunes {
		s = strings.TrimSpace(string(r[:maxClientNameRunes-1])) + "…"
	}
	return s
}

// returnAddress is where an approval's code goes, as the phone shows it: the
// host, with the scheme unless it is https. Characters outside ASCII stay
// escaped.
func returnAddress(redirectURI string) string {
	u, err := url.Parse(redirectURI)
	if err != nil || u.Host == "" {
		return printable(redirectURI)
	}
	return strings.TrimPrefix((&url.URL{Scheme: u.Scheme, Host: u.Host}).String(), "https://")
}
