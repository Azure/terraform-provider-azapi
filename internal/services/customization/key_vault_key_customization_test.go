package customization

import (
	"encoding/base64"
	"reflect"
	"testing"
)

func TestWithKeyCreateParameters(t *testing.T) {
	modulus2048 := base64.RawURLEncoding.EncodeToString(append([]byte{0xc2}, make([]byte, 255)...))

	testCases := []struct {
		name     string
		input    interface{}
		expected interface{}
	}{
		{
			name: "rsa key",
			input: map[string]interface{}{
				"key": map[string]interface{}{
					"kid":     "https://example.vault.azure.net/keys/rsa/0123",
					"kty":     "RSA",
					"key_ops": []interface{}{"wrapKey", "unwrapKey"},
					"n":       modulus2048,
					"e":       "AQAB",
				},
				"attributes": map[string]interface{}{"enabled": true},
				"tags":       map[string]interface{}{"env": "test"},
			},
			expected: map[string]interface{}{
				"key": map[string]interface{}{
					"kid":     "https://example.vault.azure.net/keys/rsa/0123",
					"kty":     "RSA",
					"key_ops": []interface{}{"wrapKey", "unwrapKey"},
					"n":       modulus2048,
					"e":       "AQAB",
				},
				"attributes":      map[string]interface{}{"enabled": true},
				"tags":            map[string]interface{}{"env": "test"},
				"kty":             "RSA",
				"key_ops":         []interface{}{"wrapKey", "unwrapKey"},
				"key_size":        float64(2048),
				"public_exponent": float64(65537),
			},
		},
		{
			name: "ec key",
			input: map[string]interface{}{
				"key": map[string]interface{}{
					"kid":     "https://example.vault.azure.net/keys/ec/0123",
					"kty":     "EC",
					"crv":     "P-256",
					"key_ops": []interface{}{"sign", "verify"},
					"x":       "AQ",
					"y":       "Ag",
				},
			},
			expected: map[string]interface{}{
				"key": map[string]interface{}{
					"kid":     "https://example.vault.azure.net/keys/ec/0123",
					"kty":     "EC",
					"crv":     "P-256",
					"key_ops": []interface{}{"sign", "verify"},
					"x":       "AQ",
					"y":       "Ag",
				},
				"kty":     "EC",
				"crv":     "P-256",
				"key_ops": []interface{}{"sign", "verify"},
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			actual := withKeyCreateParameters(tc.input)
			if !reflect.DeepEqual(actual, tc.expected) {
				t.Fatalf("expected %#v, got %#v", tc.expected, actual)
			}
		})
	}
}
