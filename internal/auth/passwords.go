package auth

import (
	"strings"
	"unicode/utf8"

	"obraflow-back/internal/httpx"
)

var commonPasswords = map[string]struct{}{
	"123456789012":  {},
	"password1234":  {},
	"password123!":  {},
	"qwertyuiop12":  {},
	"contraseña123": {},
	"contrasena123": {},
	"adminadmin12":  {},
	"letmein12345":  {},
	"iloveyou1234":  {},
	"welcome12345":  {},
}

// ValidatePassword enforces the 12-128 character length and common-password rules.
func ValidatePassword(field, value string) *httpx.ValidationIssue {
	length := utf8.RuneCountInString(value)
	if length < 12 {
		return &httpx.ValidationIssue{Path: field, Message: "La contraseña debe tener al menos 12 caracteres"}
	}
	if length > 128 {
		return &httpx.ValidationIssue{Path: field, Message: "La contraseña no puede superar 128 caracteres"}
	}
	if _, common := commonPasswords[strings.ToLower(value)]; common {
		return &httpx.ValidationIssue{Path: field, Message: "La contraseña es demasiado común"}
	}
	return nil
}
