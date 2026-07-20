package transfer

import (
	"hash/crc32"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateChecksumBounds(t *testing.T) {
	s := &blockReadStream{
		checksumTab: crc32.IEEETable,
		chunkIndex:  0,
	}

	err := s.validateChecksum([]byte("data"))
	require.Error(t, err)
	assert.Equal(t, errInvalidChecksum, err)
}

func TestValidateChecksumMatch(t *testing.T) {
	data := []byte("hello")
	sum := crc32.Checksum(data, crc32.IEEETable)

	s := &blockReadStream{
		checksumTab: crc32.IEEETable,
		chunkIndex:  0,
	}
	_, err := s.checksums.Write([]byte{
		byte(sum >> 24), byte(sum >> 16), byte(sum >> 8), byte(sum),
	})
	require.NoError(t, err)

	err = s.validateChecksum(data)
	assert.NoError(t, err)
}
