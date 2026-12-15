package secretbox

import (
	"errors"
	"testing"
)

func TestBox(t *testing.T) {
	b := New("pass")
	s, err := b.Seal([]byte("token"), []byte("row1"))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := b.Open(s, []byte("row1")); err != nil || string(out) != "token" {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := b.Open(s, []byte("row2")); err == nil {
		t.Fatal("opened with other aad")
	}
	if _, err := New("other").Open(s, []byte("row1")); err == nil {
		t.Fatal("opened with other key")
	}
	if _, err := New("").Seal([]byte("x"), nil); !errors.Is(err, ErrNoKey) {
		t.Fatal(err)
	}
}
