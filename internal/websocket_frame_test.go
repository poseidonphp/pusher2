package internal

import (
	"bytes"
	"io"
	"net"
	"testing"
	"time"

	"pusher/internal/apps"

	"github.com/gobwas/ws"
	"github.com/stretchr/testify/require"
)

// A message bigger than any write buffer goes out as one complete frame:
// Roku's WebSocket client closes the connection on a fragmented message
// whose last fragment is empty, which is how wsutil.Writer used to send one.
func TestSendWritesOneFrame(t *testing.T) {
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()

	w := &WebSocket{conn: serverSide, server: &Server{}, app: &apps.App{ReadTimeout: time.Minute}}
	msg := bytes.Repeat([]byte("x"), 20000)
	go w.Send(msg)

	_ = clientSide.SetReadDeadline(time.Now().Add(5 * time.Second))
	header, err := ws.ReadHeader(clientSide)
	require.NoError(t, err)
	require.True(t, header.Fin, "the first frame should be the whole message")
	require.Equal(t, ws.OpText, header.OpCode)
	require.EqualValues(t, len(msg), header.Length)
	payload := make([]byte, header.Length)
	_, err = io.ReadFull(clientSide, payload)
	require.NoError(t, err)
	require.Equal(t, msg, payload)
}
