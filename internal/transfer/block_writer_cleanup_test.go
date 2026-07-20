package transfer

import (
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	hdfs "github.com/fancy27/gohdfs/internal/protocol/hadoop_hdfs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
)

type closeTrackingConn struct {
	net.Conn
	closed atomic.Bool
	fail   error
}

func (c *closeTrackingConn) SetDeadline(t time.Time) error {
	if c.fail != nil {
		return c.fail
	}
	return c.Conn.SetDeadline(t)
}

func (c *closeTrackingConn) Close() error {
	c.closed.Store(true)
	return c.Conn.Close()
}

func TestConnectNextClosesConnOnHandshakeFailure(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()

	tracker := &closeTrackingConn{
		Conn: client,
		fail: errors.New("deadline failed"),
	}

	bw := &BlockWriter{
		Block: &hdfs.LocatedBlockProto{
			Locs: []*hdfs.DatanodeInfoProto{
				{
					Id: &hdfs.DatanodeIDProto{
						IpAddr:   proto.String("127.0.0.1"),
						XferPort: proto.Uint32(50010),
					},
				},
			},
		},
		DialFunc: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return tracker, nil
		},
	}

	err := bw.connectNext()
	require.Error(t, err)
	assert.True(t, tracker.closed.Load(), "conn should be closed after handshake failure")
	assert.Nil(t, bw.conn)
}

func TestFinishReleasesAckGoroutineOnWriteFailure(t *testing.T) {
	client, server := net.Pipe()
	defer server.Close()

	// Accept outbound writes so the writer is not blocked on a full pipe.
	go io.Copy(io.Discard, server)

	s := newBlockWriteStream(client, 0)
	require.NoError(t, client.Close())

	s.buf.Write(make([]byte, outboundPacketSize))
	err := s.finish()
	require.Error(t, err)

	select {
	case <-s.acksDone:
	case <-time.After(2 * time.Second):
		t.Fatal("ack goroutine did not exit after finish failure")
	}
}
