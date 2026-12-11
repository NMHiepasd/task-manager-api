package cache

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClampNonNegativeInt(t *testing.T) {
	assert.Equal(t, 0, clampNonNegativeInt(-10))
	assert.Equal(t, 0, clampNonNegativeInt(0))
	assert.Equal(t, 42, clampNonNegativeInt(42))
	assert.Equal(t, math.MaxInt, clampNonNegativeInt(math.MaxInt64))
}
