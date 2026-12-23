package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"strings"
)

const (
	cosBase        = "https://audioforge-1306764824.cos.ap-shanghai.myqcloud.com/auralux/updates/"
	manifestLimit  = 65536
	productID      = "auralux"
	updateChannel  = "stable"
	updatePlatform = "windows-x64"
)

//go:embed update_data/auralux.p256
var publicPin string

// GitHub v2.0.0 shipped before latest.json became a release asset.
// This exact signed manifest is usable only for that tag and digest.
//
//go:embed update_data/github-v2.0.0.json
var github200 []byte

var errInvalid = errors.New("更新清单验证失败")
var errObsolete = errors.New("更新源版本低于当前版本")

func pinnedUpdateKey() (*ecdsa.PublicKey, error) {
	pin := strings.TrimSpace(publicPin)
	if len(pin) != 144 || !strings.HasPrefix(pin, "4543533120000000") || strings.ToUpper(pin) != pin {
		return nil, errInvalid
	}
	b, err := hex.DecodeString(pin[16:])
	if err != nil {
		return nil, errInvalid
	}
	x, y := new(big.Int).SetBytes(b[:32]), new(big.Int).SetBytes(b[32:])
	curve := elliptic.P256()
	if !curve.IsOnCurve(x, y) {
		return nil, errInvalid
	}
	return &ecdsa.PublicKey{Curve: curve, X: x, Y: y}, nil
}

// Keep fields in ASCII order for Meidios.Update.v1. An omitted changelog
// and an explicit empty array have different signing bytes.
type manifest struct {
	Changelog *[]string `json:"changelog,omitempty"`
	Channel   string    `json:"channel"`
	File      string    `json:"file"`
	Platform  string    `json:"platform"`
	Product   string    `json:"product"`
	SHA256    string    `json:"sha256"`
	Signature string    `json:"signature,omitempty"`
	Size      int64     `json:"size"`
	Version   string    `json:"version"`
}

var jsEscapes = regexp.MustCompile(`\\\\|\\u202[89]`)

func (m manifest) wire() []byte {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if enc.Encode(m) != nil {
		return nil
	}
	// JSON.stringify emits literal separators. Consume escaped backslashes
	// in pairs so that literal text such as "\u2028" survives unchanged.
	return jsEscapes.ReplaceAllFunc(out.Bytes(), func(b []byte) []byte {
		switch string(b) {
		case `\u2028`:
			return []byte("\u2028")
		case `\u2029`:
			return []byte("\u2029")
		}
		return b
	})
}
func (m manifest) signingHash() [32]byte {
	m.Signature = ""
	return sha256.Sum256(append([]byte("Meidios.Update.v1\x00"), bytes.TrimSuffix(m.wire(), []byte("\n"))...))
}
func supported(v string) bool   { return stableVersion.MatchString(v) && strings.HasPrefix(v, "2.") }
func setupName(v string) string { return "AuraluxPlayer-" + v + "-windows-x64-setup.exe" }
func validDigest(s string) bool {
	_, err := hex.DecodeString(s)
	return len(s) == 64 && strings.ToLower(s) == s && err == nil
}

func verifyManifest(raw []byte, key *ecdsa.PublicKey) (manifest, error) {
	var m manifest
	if len(raw) > manifestLimit || json.Unmarshal(raw, &m) != nil || !bytes.Equal(m.wire(), raw) ||
		m.Product != productID || m.Platform != updatePlatform || m.Channel != updateChannel ||
		!supported(m.Version) || m.File != setupName(m.Version) || m.Size <= 0 || m.Size > maxSetupSize ||
		!validDigest(m.SHA256) || len(m.Signature) != 128 || strings.ToLower(m.Signature) != m.Signature {
		return manifest{}, errInvalid
	}
	if m.Changelog != nil {
		if len(*m.Changelog) > 64 {
			return manifest{}, errInvalid
		}
		for _, line := range *m.Changelog {
			if len(line) > 4096 {
				return manifest{}, errInvalid
			}
		}
	}
	sig, err := hex.DecodeString(m.Signature)
	hash := m.signingHash()
	if err != nil || key == nil || !ecdsa.Verify(key, hash[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return manifest{}, errInvalid
	}
	return m, nil
}
