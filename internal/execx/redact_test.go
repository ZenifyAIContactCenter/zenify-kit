package execx

import "testing"

func TestRedactor(t *testing.T) {
	r := NewRedactor("s3cr3tValue", "", "abc")
	if got := r.String("token=s3cr3tValue end"); got != "token=*** end" {
		t.Fatalf("seeded value not masked: %q", got)
	}
	if got := r.String("abc stays"); got != "abc stays" {
		t.Fatalf("short value must be ignored: %q", got)
	}
	if got := r.String("plain text"); got != "plain text" {
		t.Fatalf("empty value replaced everything: %q", got)
	}
	if got := r.String("mongodb://root:pw123@127.0.0.1"); got != "mongodb://root:***@127.0.0.1" {
		t.Fatalf("URI password not masked: %q", got)
	}
	r.Add("later-secret")
	if got := r.String("x later-secret y"); got != "x *** y" {
		t.Fatalf("Add not honoured: %q", got)
	}
	if got := string(r.Bytes([]byte("s3cr3tValue"))); got != "***" {
		t.Fatalf("Bytes: %q", got)
	}
	var nilR *Redactor
	if got := nilR.String("keep"); got != "keep" {
		t.Fatalf("nil redactor: %q", got)
	}
}
