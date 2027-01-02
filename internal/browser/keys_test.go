package browser

import (
	"strings"
	"testing"

	"june/internal/input"
)

// Every key of June's browser is known by the name the gate reads for it.
func TestKeysAreNamedAsTheGateNamesThem(t *testing.T) {
	for name, key := range namedKeys {
		for _, written := range []string{name, " " + strings.ToUpper(name), strings.TrimSpace(key.key)} {
			got := input.KeyNames(written)[0]
			if written != "" && namedKeys[got] != key {
				t.Errorf("%q is read as %q", written, got)
			}
		}
	}
}
