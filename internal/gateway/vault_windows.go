//go:build windows

package gateway

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

func DesktopKey(dir string) ([]byte, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "vault.dpapi")
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if _, dbErr := os.Stat(filepath.Join(dir, "gateway.db")); !errors.Is(dbErr, os.ErrNotExist) {
			return nil, errors.New("existing vault requires its original DPAPI key file")
		}
		raw := make([]byte, 32)
		rand.Read(raw)
		protected, protectErr := dpapi(raw, true)
		clear(raw)
		if protectErr != nil {
			return nil, protectErr
		}
		if err := atomicKeyFile(path, protected); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, err
	}
	return dpapi(data, false)
}

func dpapi(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("empty DPAPI key file")
	}
	input := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var output windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	} else {
		err = windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	}
	runtime.KeepAlive(data)
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	native := unsafe.Slice(output.Data, output.Size)
	result := append([]byte(nil), native...)
	clear(native)
	return result, nil
}
