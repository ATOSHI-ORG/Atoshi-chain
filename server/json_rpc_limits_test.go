package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ethrpc "github.com/ethereum/go-ethereum/rpc"
	"github.com/stretchr/testify/require"
)

type limitsTestAPI struct{ calls int }

func (a *limitsTestAPI) Ping() int { a.calls++; return 7 }

func TestLimitBatch(t *testing.T) {
	api := &limitsTestAPI{}
	rpcServer := ethrpc.NewServer()
	defer rpcServer.Stop()
	require.NoError(t, rpcServer.RegisterName("t", api))
	srv := httptest.NewServer(limitBatch(rpcServer))
	defer srv.Close()

	call := `{"jsonrpc":"2.0","id":1,"method":"t_ping","params":[]}`
	batch := func(n int) string { return " [" + strings.TrimSuffix(strings.Repeat(call+",", n), ",") + "]" }
	post := func(body string) (int, string) {
		resp, err := http.Post(srv.URL, "application/json", strings.NewReader(body))
		require.NoError(t, err)
		defer resp.Body.Close()
		out, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(out)
	}

	_, out := post(call)
	require.Contains(t, out, `"result":7`)
	require.Equal(t, 1, api.calls)

	_, out = post(batch(maxBatchItems))
	require.Equal(t, maxBatchItems, strings.Count(out, `"result":7`))

	api.calls = 0
	_, out = post(batch(maxBatchItems + 1))
	require.Contains(t, out, "batch too large")
	require.Zero(t, api.calls, "none of an oversized batch may run")

	_, out = post(`[{"jsonrpc"`)
	require.Contains(t, out, "error")

	status, _ := post(strings.Repeat(" ", maxRequestBytes+1))
	require.Equal(t, http.StatusRequestEntityTooLarge, status)
}
