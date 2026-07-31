// Package ids defines injectable ID generation.
package ids

import (
	"crypto/rand"
	"io"
	"sync"

	"github.com/oklog/ulid/v2"
)

type Generator interface {
	New() (string, error)
}

type ULIDGenerator struct {
	mu      sync.Mutex
	entropy io.Reader
}

func NewULIDGenerator() *ULIDGenerator {
	return &ULIDGenerator{entropy: ulid.Monotonic(rand.Reader, 0)}
}

func (g *ULIDGenerator) New() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	id, err := ulid.New(ulid.Now(), g.entropy)
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

type Fixed string

func (f Fixed) New() (string, error) {
	return string(f), nil
}
