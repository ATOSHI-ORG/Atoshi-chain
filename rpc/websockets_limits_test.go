package rpc

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cosmossdk.io/log"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
)

func TestWebsocketServerLimits(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		_, _ = w.Write([]byte(`{"result":7}`))
	}))
	defer backend.Close()

	free, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := free.Addr().String()
	require.NoError(t, free.Close())

	s := &websocketsServer{
		rpcAddr:  strings.TrimPrefix(backend.URL, "http://"),
		wsAddr:   addr,
		logger:   log.NewNopLogger(),
		maxConns: 1,
	}
	s.Start()

	dialer := websocket.Dialer{HandshakeTimeout: time.Second}
	var conn *websocket.Conn
	require.Eventually(t, func() bool {
		conn, _, err = dialer.Dial("ws://"+addr, nil)
		return err == nil
	}, 5*time.Second, 50*time.Millisecond)

	require.NoError(t, conn.WriteMessage(websocket.TextMessage, []byte(`[{"id":1}]`)))
	_, msg, err := conn.ReadMessage()
	require.NoError(t, err)
	require.Contains(t, string(msg), "7")

	_, _, err = dialer.Dial("ws://"+addr, nil)
	require.Error(t, err, "the connection limit applies")

	_ = conn.WriteMessage(websocket.TextMessage, make([]byte, maxWSMessageBytes+1))
	_, _, err = conn.ReadMessage()
	require.Error(t, err, "an oversized message closes the connection")
	_ = conn.Close()

	require.Eventually(t, func() bool {
		conn, _, err = dialer.Dial("ws://"+addr, nil)
		return err == nil
	}, 5*time.Second, 50*time.Millisecond, "closing a connection frees its place")
	_ = conn.Close()
}
