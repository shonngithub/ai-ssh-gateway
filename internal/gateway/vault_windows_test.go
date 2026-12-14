//go:build windows

package gateway

import (
	"bytes"
	"testing"
)

func TestDesktopKeyFirstLaunch(t *testing.T) {
	dir := t.TempDir()
	key, err := DesktopKey(dir)
	if err != nil || len(key) != 32 {
		t.Fatalf("first key creation: %v", err)
	}
	stored, err := DesktopKey(dir)
	if err != nil || !bytes.Equal(stored, key) {
		t.Fatalf("existing key could not be restored: %v", err)
	}
}
