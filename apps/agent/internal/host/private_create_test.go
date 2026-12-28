package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPrivateCreateConcurrentLogin(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "account"), 0700); err != nil {
		t.Fatal(err)
	}
	results := make(chan bool, 8)
	for range cap(results) {
		go func() {
			ack, err := CreatePrivateFile(root, "/account/login", []byte("fixture"))
			if err != nil || ack["created"] == nil {
				t.Error("missing private create acknowledgement")
			}
			results <- ack["created"] == true
		}()
	}
	created := 0
	for range cap(results) {
		if <-results {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("winners %d", created)
	}
	if ack, err := CreatePrivateFile(root, "/account/login", []byte("replacement")); err != nil || ack["created"] != false {
		t.Fatal("replacement allowed")
	}
	name := filepath.Join(root, "account", "login")
	st, err := os.Stat(name)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("unsafe permissions")
	}
	if data, err := os.ReadFile(name); err != nil || string(data) != "fixture" {
		t.Fatal("existing login changed")
	}
	if err := os.Symlink("account", filepath.Join(root, "alias")); err != nil {
		t.Skip("symlinks unavailable")
	}
	if _, err := CreatePrivateFile(root, "/alias/other", nil); err == nil {
		t.Fatal("followed intermediate link")
	}
	if err := os.Symlink("login", filepath.Join(root, "account", "alias")); err != nil {
		t.Fatal(err)
	}
	if ack, err := CreatePrivateFile(root, "/account/alias", nil); err == nil && ack["created"] != false {
		t.Fatal("replaced link")
	}
}
