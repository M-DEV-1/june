package browser

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"strings"
	"testing"
)

func TestDecryptOpensOnlyItsOwnDomain(t *testing.T) {
	key := cookieKey("invented keyring password")
	block, _ := aes.NewCipher(key)
	for length := range 40 {
		value := strings.Repeat("x", length)
		sum := sha256.Sum256([]byte(".example.com"))
		plain := append(sum[:], value...)
		pad := aes.BlockSize - len(plain)%aes.BlockSize
		plain = append(plain, strings.Repeat(string(rune(pad)), pad)...)
		cipher.NewCBCEncrypter(block, []byte(strings.Repeat(" ", aes.BlockSize))).CryptBlocks(plain, plain)
		if got, err := decrypt(plain, key, ".example.com", true); err != nil || got != value {
			t.Fatal(length, got, err)
		}
		if _, err := decrypt(plain, key, ".other.com", true); err == nil {
			t.Fatal("opened for another domain")
		}
	}
}
