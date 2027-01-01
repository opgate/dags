package graphlinks

import (
	"crypto/hmac"
	"crypto/sha256"
	"math/big"
	"strings"
)

// Id lengths, counted after the dash.
const (
	MinIDLen = 6
	MaxIDLen = 8
)

const (
	letters = "abcdefghijklmnopqrstuvwxyz"
	base36  = "0123456789abcdefghijklmnopqrstuvwxyz"
)

// KeyInput and AddrInput are the two things an id is minted from: a source
// key, or (for a provisional record or a routed name) an address. The tag
// keeps a key that happens to look like an address from minting its id.
func KeyInput(k Key) string      { return "key:" + string(k) }
func AddrInput(a Address) string { return "addr:" + string(a) }

// Mint returns the id for input under prefix, n characters long. A public
// source's id is a plain hash, so any two stores mint the same id for the
// same key. A private source's id is an HMAC under the channel key, so the id
// says nothing about the key to someone without it.
//
// The first character is always a letter, so a minted id can never be read
// as a number: "gh-123" is issue 123, never a prefix of an id. A longer id
// begins with the shorter one, so lengthening on a collision keeps the prefix.
func Mint(prefix, input string, channelKey []byte, n int) ID {
	// The domain bytes are part of the ID format, independent of the product name.
	msg := []byte("dags-id\x00" + prefix + "\x00" + input)
	var d []byte
	if channelKey != nil {
		m := hmac.New(sha256.New, channelKey)
		m.Write(msg)
		d = m.Sum(nil)
	} else {
		s := sha256.Sum256(msg)
		d = s[:]
	}
	var b strings.Builder
	b.WriteString(prefix)
	b.WriteByte('-')
	b.WriteByte(letters[int(d[0])%26])
	rest := new(big.Int).SetBytes(d[1:])
	base := big.NewInt(36)
	mod := new(big.Int)
	for i := 1; i < n; i++ {
		rest.DivMod(rest, base, mod)
		b.WriteByte(base36[mod.Int64()])
	}
	return ID(b.String())
}
