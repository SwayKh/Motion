package email

import (
	"strings"
	"testing"
)

func TestSMTPRejectsHeaderNewlinesBeforeDialing(t *testing.T) {
	sender := &SMTP{Host: "127.0.0.1", Port: 1, From: "motion@example.com", RequireTLS: true}
	if err := sender.Send("victim@example.com\r\nBcc: attacker@example.com", "subject", "body"); err == nil || !strings.Contains(err.Error(), "newline") {
		t.Fatalf("recipient newline error = %v", err)
	}
	sender.From = "motion@example.com\r\nBcc: attacker@example.com"
	if err := sender.Send("victim@example.com", "subject", "body"); err == nil || !strings.Contains(err.Error(), "newline") {
		t.Fatalf("sender newline error = %v", err)
	}
}

func TestSanitizeHeader(t *testing.T) {
	if got := sanitizeHeader("hello\r\nBcc: attacker@example.com"); strings.ContainsAny(got, "\r\n") {
		t.Fatalf("sanitizeHeader left a newline: %q", got)
	}
}
