package transfer

import (
	"testing"

	hdfs "github.com/fancy27/gohdfs/internal/protocol/hadoop_hdfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

func TestBlockReaderSkipUpdatesOffset(t *testing.T) {
	stream := &blockReadStream{
		chunkIndex:   0,
		numChunks:    1,
		packetLength: 1000,
		chunkSize:    1000,
	}
	stream.chunk.Write(make([]byte, 1000))

	br := &BlockReader{
		Offset: 100,
		Block: &hdfs.LocatedBlockProto{
			B: &hdfs.ExtendedBlockProto{
				NumBytes: proto.Uint64(10000),
			},
		},
		stream: stream,
	}

	err := br.Skip(50)
	require.NoError(t, err)
	assert.Equal(t, int64(150), br.Offset)
}
