// SPDX-License-Identifier: AGPL-3.0-or-later
package integrations

import (
	"strings"
	"testing"
)

func TestCryptoReadsPinnedTypeScriptVector(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	const fixture = "AAECAwQFBgcICQoL3xct12k2olZPFCbojnfGskr6xzige57j35GKrtdKHFwFofOPiABvDDK1l9R79ijeuxH4"
	for i := 0; i < 2; i++ {
		plain, err := decrypt(secret, "connector:any", fixture)
		if err != nil || string(plain) != `{"apiKey":"sk-test","enabled":true}` {
			t.Fatalf("decrypt vector attempt %d: %q %v", i, plain, err)
		}
	}
	encoded, err := encrypt(secret, "connector:any", []byte(`{"ok":true}`))
	if err != nil || !strings.HasPrefix(encoded, "v2:") {
		t.Fatalf("v2 write expected: %q %v", encoded, err)
	}
	plain, err := decrypt(secret, "connector:any", encoded)
	if err != nil || string(plain) != `{"ok":true}` {
		t.Fatalf("same-scope round trip: %q %v", plain, err)
	}
	if _, err = decrypt(secret, "different-scope", encoded); err == nil {
		t.Fatal("v2 ciphertext decrypted under different scope")
	}
}
