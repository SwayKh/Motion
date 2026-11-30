package auth

import "testing"

func TestValidateEmail(t *testing.T) {
	valid := []string{
		"user@example.com",
		"first.last+tag@sub.example.co.uk",
		"USER@EXAMPLE.COM",
	}
	for _, email := range valid {
		if !ValidateEmail(email) {
			t.Errorf("ValidateEmail(%q) = false, want true", email)
		}
	}

	invalid := []string{
		"",
		"user",
		"user@example",
		"@example.com",
		"user@",
		"user@@example.com",
		"user name@example.com",
		"user@example.com\r\nBcc: victim@example.com",
		"user\n@example.com",
		".user@example.com",
		"user.@example.com",
		"user..name@example.com",
		"user@example..com",
		"Name <user@example.com>",
	}
	for _, email := range invalid {
		if ValidateEmail(email) {
			t.Errorf("ValidateEmail(%q) = true, want false", email)
		}
	}
}
