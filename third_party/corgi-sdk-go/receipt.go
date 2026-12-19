package corgi

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

const ReceiptURI = "https://corgi.internal/ext/receipt/v1"

type JWKS struct {
	Keys []JWK `json:"keys"`
}
type JWK struct {
	Kid string `json:"kid"`
	Kty string `json:"kty"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Alg string `json:"alg,omitempty"`
	Use string `json:"use,omitempty"`
}

func decode(s string) []byte {
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || strings.ContainsAny(s, "\r\n") {
		return nil
	}
	return b
}

// VerifyReceipt checks receipt/v1 against the exact original output bytes.
func VerifyReceipt(receipt Object, jwks JWKS, taskID string, output []byte) bool {
	token, _ := receipt["jws"].(string)
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return false
	}
	var h Object
	if json.Unmarshal(decode(parts[0]), &h) != nil || h["alg"] != "EdDSA" {
		return false
	}
	kid, _ := h["kid"].(string)
	_, crit := h["crit"]
	_, b64 := h["b64"]
	if kid == "" || crit || b64 {
		return false
	}
	for _, key := range jwks.Keys {
		if key.Kid != kid {
			continue
		}
		pub := decode(key.X)
		if key.Kty != "OKP" || key.Crv != "Ed25519" || key.Alg != "" && key.Alg != "EdDSA" || key.Use != "" && key.Use != "sig" || len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, []byte(parts[0]+"."+parts[1]), decode(parts[2])) {
			return false
		}
		var claims Object
		if json.Unmarshal(decode(parts[1]), &claims) != nil {
			return false
		}
		for _, field := range []string{"receiptId", "taskId", "attemptId", "nodeId", "issuedAt", "outputSha256"} {
			v, _ := claims[field].(string)
			if v == "" || v != receipt[field] {
				return false
			}
		}
		return claims["taskId"] == taskID && claims["outputSha256"] == fmt.Sprintf("%x", sha256.Sum256(output))
	}
	return false
}
