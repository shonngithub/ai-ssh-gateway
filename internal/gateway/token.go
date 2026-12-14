package gateway

import (
	"crypto/rand"
	"encoding/hex"
)

func GenerateToken() string {
	var value [32]byte
	rand.Read(value[:])
	return hex.EncodeToString(value[:])
}
