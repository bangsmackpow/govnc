package rfb

import (
	"crypto/des"
	"errors"
)

// VNCAuthResponse computes the classic VNC Authentication response: the
// password padded/truncated to 8 bytes, each byte bit-reversed, used as a DES
// ECB key to encrypt the 16-byte challenge.
func VNCAuthResponse(password string, challenge []byte) ([]byte, error) {
	if len(challenge) != 16 {
		return nil, errors.New("VNC challenge must be 16 bytes")
	}
	var key [8]byte
	passwordBytes := latin1Bytes(password)
	copy(key[:], passwordBytes[:min(len(passwordBytes), 8)])
	for i := range key {
		key[i] = reverseByte(key[i])
	}
	block, err := des.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	result := make([]byte, 16)
	block.Encrypt(result[0:8], challenge[0:8])
	block.Encrypt(result[8:16], challenge[8:16])
	return result, nil
}

func reverseByte(value byte) byte {
	result := byte(0)
	for i := 0; i < 8; i++ {
		result = result<<1 | (value & 1)
		value >>= 1
	}
	return result
}
