package shortener

import (
	"crypto/rand"
	"math/big"
)

const (
	// Base62 alphabet (a-z, A-Z, 0-9)
	base62Chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	// Default short code length
	defaultLength = 6
)

// Generator handles short code generation
type Generator struct {
	length int
}

// NewGenerator creates a new generator with default length
func NewGenerator() *Generator {
	return &Generator{
		length: defaultLength,
	}
}

// NewGeneratorWithLength creates a generator with custom length
func NewGeneratorWithLength(length int) *Generator {
	if length < 4 || length > 12 {
		length = defaultLength
	}
	return &Generator{
		length: length,
	}
}

// Generate creates a random base62 short code
func (g *Generator) Generate() (string, error) {
	result := make([]byte, g.length)
	maxIdx := big.NewInt(int64(len(base62Chars)))

	for i := 0; i < g.length; i++ {
		num, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", err
		}
		result[i] = base62Chars[num.Int64()]
	}

	return string(result), nil
}

// GenerateCustom creates a short code with custom length
func (g *Generator) GenerateCustom(length int) (string, error) {
	if length < 4 || length > 12 {
		length = g.length
	}

	result := make([]byte, length)
	maxIdx := big.NewInt(int64(len(base62Chars)))

	for i := 0; i < length; i++ {
		num, err := rand.Int(rand.Reader, maxIdx)
		if err != nil {
			return "", err
		}
		result[i] = base62Chars[num.Int64()]
	}

	return string(result), nil
}

// IsValidShortCode checks if a string is a valid short code format
func (g *Generator) IsValidShortCode(code string) bool {
	if len(code) < 4 || len(code) > 12 {
		return false
	}

	for _, char := range code {
		valid := false
		for _, validChar := range base62Chars {
			if char == validChar {
				valid = true
				break
			}
		}
		if !valid {
			return false
		}
	}

	return true
}

// GetLength returns the default length
func (g *Generator) GetLength() int {
	return g.length
}
