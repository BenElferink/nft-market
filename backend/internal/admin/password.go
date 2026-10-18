package admin

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"golang.org/x/crypto/argon2"
	"strconv"
	"strings"
)

type passwordHash struct {
	memory, iterations uint32
	parallelism        uint8
	salt, key          []byte
}

func HashPassword(password string) (string, error) {
	if len(password) < 24 || len(password) > 256 || strings.ContainsAny(password, "\r\n") {
		return "", errors.New("password must contain 24 to 256 bytes without newlines")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, 3, 64*1024, 1, 32)
	return fmt.Sprintf("$argon2id$v=19$m=65536,t=3,p=1$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}
func parseHash(raw string) (passwordHash, error) {
	var p passwordHash
	bad := errors.New("invalid password hash")
	if len(raw) > 512 {
		return p, bad
	}
	parts := strings.Split(raw, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" || parts[2] != "v=19" {
		return p, bad
	}
	params := strings.Split(parts[3], ",")
	if len(params) != 3 {
		return p, bad
	}
	values := make([]uint64, 3)
	for i, key := range []string{"m=", "t=", "p="} {
		if !strings.HasPrefix(params[i], key) {
			return p, bad
		}
		n, e := strconv.ParseUint(strings.TrimPrefix(params[i], key), 10, 32)
		if e != nil {
			return p, bad
		}
		values[i] = n
	}
	if values[0] != 64*1024 || values[1] != 3 || values[2] != 1 {
		return p, bad
	}
	var e error
	p.salt, e = base64.RawStdEncoding.Strict().DecodeString(parts[4])
	if e != nil || len(p.salt) != 16 {
		return p, bad
	}
	p.key, e = base64.RawStdEncoding.Strict().DecodeString(parts[5])
	if e != nil || len(p.key) != 32 {
		return p, bad
	}
	p.memory = uint32(values[0])
	p.iterations = uint32(values[1])
	p.parallelism = uint8(values[2])
	return p, nil
}
func verifyPassword(password, raw string) bool {
	p, e := parseHash(raw)
	if e != nil || len(password) > 256 {
		return false
	}
	actual := argon2.IDKey([]byte(password), p.salt, p.iterations, p.memory, p.parallelism, uint32(len(p.key)))
	return subtle.ConstantTimeCompare(actual, p.key) == 1
}
