package apikey

import (
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	for _, tc := range []struct {
		name, value, want string
		valid             bool
	}{
		{"punctuation", " key:with=punctuation! ", "key:with=punctuation!", true},
		{"newline around", "\nsecret-123\n", "secret-123", true},
		{"empty", "  ", "", false},
		{"internal space", "key value", "", false},
		{"header injection", "key\r\nInjected: yes", "", false},
		{"too long", strings.Repeat("x", 4097), "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Normalize(tc.value)
			if (err == nil) != tc.valid || got != tc.want {
				t.Fatalf("Normalize() = %q, %v", got, err)
			}
		})
	}
}
