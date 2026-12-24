//go:build !ios && (amd64 || arm64)

package native

import "testing"

func TestAudioToolboxSymbols(t *testing.T) {
	a, err := loadQueue()
	if err != nil || a.callback == 0 {
		t.Fatal(err)
	}
	if _, err := Open("invalid", 48000); err == nil {
		t.Fatal("ignored endpoint")
	}
}
