package pdf

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"fmt"
	"strings"
)

type protection struct {
	user, owner string
	permissions int32
}

func protectionFor(user, owner string, allowed []string) (*protection, error) {
	// Restrict input to the printable ASCII subset of SASLprep. Never silently
	// truncate a password or map two distinct inputs onto the same credential.
	for _, password := range []string{user, owner} {
		if len(password) > 127 || strings.IndexFunc(password, func(r rune) bool { return r < 32 || r > 126 }) >= 0 {
			return nil, newError(ErrInvalidConfig, "PDF passwords must use at most 127 printable ASCII bytes")
		}
	}
	if user == "" || owner == "" || user == owner {
		return nil, newError(ErrInvalidConfig, "provide distinct, nonempty PDF user and owner passwords")
	}
	// ISO 32000-2 Table 22. Reserved bits and accessibility are always set.
	flags := int32(-3392) // 0xfffff2c0
	for _, permission := range allowed {
		switch permission {
		case "print":
			flags |= 1 << 2
		case "modify":
			flags |= 1 << 3
		case "copy":
			flags |= 1 << 4
		case "add", "annotate":
			flags |= 1 << 5
		case "fill-forms":
			flags |= 1 << 8
		case "assemble":
			flags |= 1 << 10
		case "print-high-resolution":
			flags |= 1<<2 | 1<<11
		case "accessibility": // Required in PDF 2.0.
		case "RC4", "rc4", "AES-128", "aes-128":
			return nil, newError(ErrUnsupported, "only PDF AES-256 revision 6 is supported")
		default:
			return nil, newError(ErrInvalidConfig, "unknown PDF permission")
		}
	}
	return &protection{user, owner, flags}, nil
}

// ISO 32000-2 algorithm 2.B. The AES-128 step here is internal to
// revision 6 password hashing. Document encryption always uses AES-256.
func revision6Hash(password string, salt, user []byte) []byte {
	h := sha256.New()
	h.Write([]byte(password))
	h.Write(salt)
	h.Write(user)
	k := h.Sum(nil)
	buf := make([]byte, 0, 64*(len(password)+64+len(user)))
	for round := 1; ; round++ {
		buf = append(buf[:0], password...)
		buf = append(buf, k...)
		buf = append(buf, user...)
		for i := 0; i < 6; i++ {
			buf = append(buf, buf...)
		}
		block, _ := aes.NewCipher(k[:16])
		cipher.NewCBCEncrypter(block, k[16:32]).CryptBlocks(buf, buf)
		sum := 0
		for _, b := range buf[:16] {
			sum += int(b)
		}
		switch sum % 3 {
		case 0:
			v := sha256.Sum256(buf)
			k = v[:]
		case 1:
			v := sha512.Sum384(buf)
			k = v[:]
		case 2:
			v := sha512.Sum512(buf)
			k = v[:]
		}
		if round >= 64 && int(buf[len(buf)-1]) <= round-32 {
			return k[:32]
		}
	}
}

type pdfEncryption struct {
	block      cipher.Block
	dictionary string
	id         [16]byte
}

func newEncryption(p *protection) *pdfEncryption {
	var key [32]byte
	rand.Read(key[:])
	block, _ := aes.NewCipher(key[:])
	e := &pdfEncryption{block: block}
	rand.Read(e.id[:])
	// Algorithms 8 and 9 specify a zero IV solely for wrapping the random
	// file key under each independently salted, single-use password key.
	entry := func(password string, user []byte) ([]byte, []byte) {
		var salts [16]byte
		rand.Read(salts[:])
		record := append(revision6Hash(password, salts[:8], user), salts[:]...)
		wrapping, _ := aes.NewCipher(revision6Hash(password, salts[8:], user))
		encrypted := make([]byte, 32)
		cipher.NewCBCEncrypter(wrapping, make([]byte, aes.BlockSize)).CryptBlocks(encrypted, key[:])
		return record, encrypted
	}
	u, ue := entry(p.user, nil)
	o, oe := entry(p.owner, u)
	var perms [16]byte
	binary.LittleEndian.PutUint64(perms[:8], uint64(int64(p.permissions)))
	copy(perms[8:12], "Tadb")
	rand.Read(perms[12:])
	block.Encrypt(perms[:], perms[:])
	e.dictionary = fmt.Sprintf("<< /Filter /Standard /V 5 /Length 256 /R 6 /P %d /U <%X> /UE <%X> /O <%X> /OE <%X> /Perms <%X> /EncryptMetadata true /CF << /StdCF << /CFM /AESV3 /AuthEvent /DocOpen /Length 32 >> >> /StmF /StdCF /StrF /StdCF >>", p.permissions, u, ue, o, oe, perms)
	return e
}

func (e *pdfEncryption) encrypt(plain []byte) []byte {
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	out := make([]byte, aes.BlockSize+len(plain)+pad)
	iv, data := out[:aes.BlockSize], out[aes.BlockSize:]
	rand.Read(iv)
	copy(data, plain)
	copy(data[len(plain):], bytes.Repeat([]byte{byte(pad)}, pad))
	cipher.NewCBCEncrypter(e.block, iv).CryptBlocks(data, data)
	return out
}
